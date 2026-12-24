package booking

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"kettik/internal/halyk"
)

const (
	// A payment page may be paid long after it was opened, so an unpaid attempt
	// is asked about for a day: every 20 s at first, then ever more rarely.
	checkFor = 24 * time.Hour
	// Refund tries back off 1, 2, 4 … 64 minutes, then the operator takes over.
	refundTries = 8
)

// Payments settles attempts and refunds with the provider. The API and the
// worker both use it; halyk is nil when the provider isn't configured.
type Payments struct {
	db    *pgxpool.Pool
	halyk *halyk.Client
}

func NewPayments(db *pgxpool.Pool, h *halyk.Client) *Payments { return &Payments{db, h} }

// Credit settles a provider-confirmed charge exactly once. The caller has
// already checked the charge with the provider; amount is in tiyn.
func (p *Payments) Credit(ctx context.Context, paymentID, chargeID string, amount int64) error {
	var roomID string
	if err := p.db.QueryRow(ctx, `select room_id::text from payments where id = $1`, paymentID).Scan(&roomID); err != nil {
		return err
	}
	// Marking the payment and settling the place share one transaction, so a
	// repeated event finds it succeeded and changes nothing.
	return change(ctx, p.db, roomID, func(tx pgx.Tx, rm *room, t time.Time) error {
		var holdID, status string
		var want int64
		err := tx.QueryRow(ctx, `select hold_id::text, status, amount from payments where id = $1 for update`, paymentID).
			Scan(&holdID, &status, &want)
		if err != nil {
			return err
		}
		if status == "succeeded" {
			return nil
		}
		if amount != want {
			return errors.New("payment amount mismatch: " + paymentID)
		}
		_, err = tx.Exec(ctx, `
			update payments set status = 'succeeded', charge_id = nullif($2, ''), next_check = null where id = $1`, paymentID, chargeID)
		if err != nil {
			return err
		}
		rm.credit(paymentID, holdID, t)
		return nil
	})
}

// Check asks the provider what became of an attempt and settles it. A
// notification, the player coming back and the worker's poll all end up here;
// none of them is trusted by itself.
func (p *Payments) Check(ctx context.Context, paymentID string) error {
	var invoice, amount int64
	var status string
	err := p.db.QueryRow(ctx, `
		select invoice, amount, status from payments where id = $1 and provider = 'halyk'`, paymentID).
		Scan(&invoice, &amount, &status)
	if err != nil {
		return err
	}
	if status == "succeeded" || p.halyk == nil {
		return nil
	}
	ch, err := p.halyk.Status(ctx, strconv.FormatInt(invoice, 10))
	if err != nil {
		return errors.Join(err, p.again(ctx, paymentID, "no answer", "pending", "review"))
	}
	switch ch.State {
	case halyk.Charged:
		if ch.Amount != amount || ch.Currency != halyk.Currency || ch.Terminal != p.halyk.Terminal ||
			ch.Invoice != strconv.FormatInt(invoice, 10) {
			return p.stop(ctx, paymentID, "review", fmt.Sprintf("charge %s is not this order: invoice %s, %d tiyn, %s, terminal %s",
				ch.ID, ch.Invoice, ch.Amount, ch.Currency, ch.Terminal))
		}
		return p.Credit(ctx, paymentID, ch.ID, ch.Amount)
	case halyk.Refunded:
		return p.stop(ctx, paymentID, "failed", "refunded at the provider before kettik counted it")
	case halyk.Failed, halyk.Released:
		// Still asked about: the page lets the player try another card.
		return p.again(ctx, paymentID, ch.Name, "failed", "failed")
	case halyk.Held:
		return p.again(ctx, paymentID, ch.Name, "pending", "review")
	default:
		return p.again(ctx, paymentID, ch.Name, "pending", "failed")
	}
}

// stop ends the checks. A payment credited meanwhile stays as it is.
func (p *Payments) stop(ctx context.Context, id, status, note string) error {
	log.Printf("payment %s: %s: %s", id, status, note)
	_, err := p.db.Exec(ctx, `
		update payments set status = $2, note = $3, next_check = null where id = $1 and status <> 'succeeded'`, id, status, note)
	return err
}

// again records what the provider said and plans the next check. After checkFor
// the checks stop and an attempt still open ends as last: failed when no money
// moved, review when that isn't certain.
func (p *Payments) again(ctx context.Context, id, note, status, last string) error {
	_, err := p.db.Exec(ctx, `
		update payments set
			status = case when status <> 'pending' then status
			              when created_at < now() - $4::interval then $5
			              else $3 end,
			note = $2,
			next_check = case when created_at < now() - $4::interval then null
			                  else now() + greatest(interval '20 seconds', (now() - created_at) / 10) end
		where id = $1 and status in ('pending', 'failed')`, id, note, status, checkFor, last)
	return err
}

// CheckDue asks about every attempt whose time has come.
func (p *Payments) CheckDue(ctx context.Context) error {
	if p.halyk == nil {
		return nil
	}
	// The claim lasts a minute, so a crash midway only delays the check.
	ids, err := p.claim(ctx, `
		update payments set next_check = now() + interval '1 minute' where id in (
			select id from payments where next_check <= now() order by next_check limit 20 for update skip locked)
		returning id::text`)
	for _, id := range ids {
		err = errors.Join(err, p.Check(ctx, id))
	}
	return err
}

// RefundDue moves every queued refund whose time has come.
func (p *Payments) RefundDue(ctx context.Context) error {
	ids, err := p.claim(ctx, `
		update refunds set next_try = now() + interval '2 minutes' where payment_id in (
			select r.payment_id from refunds r join payments p on p.id = r.payment_id
			where r.status = 'pending' and r.next_try <= now() and (p.provider = 'fake' or $1)
			order by r.next_try limit 20 for update of r skip locked)
		returning payment_id::text`, p.halyk != nil)
	for _, id := range ids {
		err = errors.Join(err, p.refund(ctx, id))
	}
	return err
}

func (p *Payments) claim(ctx context.Context, sql string, args ...any) ([]string, error) {
	rows, err := p.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// refund returns one charge. The provider's status is read first every time:
// an earlier try may have gone through with its answer lost.
func (p *Payments) refund(ctx context.Context, paymentID string) error {
	var provider, chargeID string
	var invoice int64
	err := p.db.QueryRow(ctx, `
		select provider, coalesce(charge_id, ''), coalesce(invoice, 0) from payments where id = $1`, paymentID).
		Scan(&provider, &chargeID, &invoice)
	if err != nil {
		return err
	}
	if provider == "fake" {
		return p.refunded(ctx, paymentID)
	}
	ch, err := p.halyk.Status(ctx, strconv.FormatInt(invoice, 10))
	if err != nil {
		return p.retry(ctx, paymentID, err)
	}
	switch {
	case ch.ID != chargeID:
		return p.retry(ctx, paymentID, fmt.Errorf("the provider shows operation %q (%s), not %s", ch.ID, ch.Name, chargeID))
	case ch.State == halyk.Refunded || ch.State == halyk.Released:
		return p.refunded(ctx, paymentID)
	case ch.State != halyk.Charged:
		return p.retry(ctx, paymentID, fmt.Errorf("nothing to refund: %s", ch.Name))
	}
	if err := p.halyk.Refund(ctx, chargeID); err != nil {
		return p.retry(ctx, paymentID, err)
	}
	return p.refunded(ctx, paymentID)
}

func (p *Payments) refunded(ctx context.Context, id string) error {
	_, err := p.db.Exec(ctx, `update refunds set status = 'done', note = '' where payment_id = $1`, id)
	return err
}

func (p *Payments) retry(ctx context.Context, id string, why error) error {
	_, err := p.db.Exec(ctx, `
		update refunds set attempts = attempts + 1, note = $2,
			status = case when attempts + 1 >= $3 then 'review' else 'pending' end,
			next_try = now() + interval '1 minute' * power(2, attempts)
		where payment_id = $1`, id, why.Error(), refundTries)
	return errors.Join(fmt.Errorf("refund %s: %w", id, why), err)
}
