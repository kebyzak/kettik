// The scenarios of docs/booking-mvp.md over HTTP, with Postgres and the Halyk
// ePay emulator. Run with TEST_DATABASE_URL set to a database of its own.
package booking_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"kettik/internal/auth"
	"kettik/internal/booking"
	"kettik/internal/business"
	"kettik/internal/halyk"
	"kettik/internal/halyk/halyktest"
	"kettik/migrations"
)

type world struct {
	*testing.T
	db    *pgxpool.Pool
	api   *httptest.Server
	bank  *halyktest.Server
	pays  *booking.Payments
	field string
	owner string
}

type game struct {
	ID, Status string
	Waiting    []string
	Places     []struct {
		State   string
		Leaving bool
		OpenAt  *time.Time
		Player  *struct{ ID, Name string }
	}
}

func (g game) count(state string) int {
	n := 0
	for _, p := range g.Places {
		if p.State == state {
			n++
		}
	}
	return n
}

var migrated sync.Once

func newWorld(t *testing.T) *world {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	migrated.Do(func() {
		goose.SetBaseFS(migrations.FS)
		goose.SetLogger(goose.NopLogger())
		sqlDB := stdlib.OpenDBFromPool(db)
		defer sqlDB.Close()
		if err := goose.SetDialect("postgres"); err != nil {
			t.Fatal(err)
		}
		if err := goose.Up(sqlDB, "."); err != nil {
			t.Fatal(err)
		}
	})
	w := &world{T: t, db: db, bank: halyktest.New()}
	// What other tests left open belongs to their banks, not to this one.
	w.exec(`update refunds set next_try = 'infinity'`)
	w.exec(`update payments set next_check = null`)
	bank := httptest.NewServer(w.bank)
	t.Cleanup(bank.Close)
	w.pays = booking.NewPayments(db, halyk.New(halyk.At(bank.URL), "test", "secret", halyktest.Terminal))

	mux := http.NewServeMux()
	w.api = httptest.NewServer(mux)
	t.Cleanup(w.api.Close)
	a := auth.New(db, []byte(strings.Repeat("s", 32)), nil)
	booking.New(db, a, w.pays, w.api.URL).Routes(mux, false)
	business.New(db, a).Routes(mux)

	w.owner = w.player("Владелец")
	w.scan(&w.field, `
		with b as (insert into businesses (name) values ('Арена') returning id),
		     m as (insert into business_members (business_id, player_id) select b.id, s.player_id from b, sessions s where s.token_hash = $1),
		     v as (insert into venues (business_id, name, address) select id, 'Арена', 'Адрес' from b returning id),
		     f as (insert into fields (venue_id, name) select id, 'Поле 1' from v returning id),
		     t as (insert into tariffs (field_id, days, from_min, to_min, price_per_hour) select id, '{1,2,3,4,5,6,7}', 0, 1440, 10000 from f)
		select id::text from f`, hash(w.owner))
	return w
}

func hash(token string) []byte { h := sha256.Sum256([]byte(token)); return h[:] }

func (w *world) scan(to any, sql string, args ...any) {
	w.Helper()
	if err := w.db.QueryRow(context.Background(), sql, args...).Scan(to); err != nil {
		w.Fatalf("%s: %v", sql, err)
	}
}

func (w *world) exec(sql string, args ...any) {
	w.Helper()
	if _, err := w.db.Exec(context.Background(), sql, args...); err != nil {
		w.Fatalf("%s: %v", sql, err)
	}
}

// player signs someone in and returns their token.
func (w *world) player(name string) string {
	w.Helper()
	var token string
	w.scan(&token, `select gen_random_uuid()::text`)
	w.exec(`with p as (insert into players (email, name) values ($1 || '@example.com', $2) returning id)
		insert into sessions (token_hash, player_id) select $3, id from p`, token, name, hash(token))
	return token
}

func (w *world) players(n int) []string {
	list := make([]string, n)
	for i := range list {
		list[i] = w.player(fmt.Sprintf("Игрок %d", i+1))
	}
	return list
}

func (w *world) call(token, method, path string, body, out any) int {
	w.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, w.api.URL+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			w.Fatalf("%s %s: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func (w *world) must(token, method, path string, body, out any) {
	w.Helper()
	if status := w.call(token, method, path, body, out); status >= 300 {
		w.Fatalf("%s %s: http %d", method, path, status)
	}
}

func (w *world) start() time.Time {
	return time.Now().Add(48 * time.Hour).Truncate(time.Hour)
}

func (w *world) create(organizer string, size int) game {
	w.Helper()
	var g game
	w.must(organizer, "POST", "/games", map[string]any{
		"fieldId": w.field, "start": w.start(), "end": w.start().Add(time.Hour), "size": size, "teams": 2, "level": "casual",
	}, &g)
	return g
}

type payment struct {
	ID, URL string
	Amount  int64
}

// open holds a place, when it isn't held yet, and opens the bank's page for it.
func (w *world) open(token, gameID string, n int) payment {
	w.Helper()
	path := fmt.Sprintf("/games/%s/places/%d", gameID, n)
	w.call(token, "POST", path+"/hold", nil, nil)
	var p payment
	w.must(token, "POST", path+"/pay", nil, &p)
	if page := w.get(p.URL); !strings.Contains(page, "halyk.pay(") {
		w.Fatalf("no bank page: %s", page)
	}
	return p
}

func (w *world) invoice(paymentID string) (id string) {
	w.Helper()
	w.scan(&id, `select invoice::text from payments where id = $1`, paymentID)
	return id
}

// charge is the bank taking the money; notify is it telling kettik.
func (w *world) charge(p payment) {
	w.Helper()
	w.bank.Pay(w.invoice(p.ID), float64(p.Amount)/100, "CHARGE")
}

func (w *world) notify(p payment) {
	w.Helper()
	res, err := http.Post(p.URL+"/notify", "application/json", strings.NewReader(`{"code":"ok"}`))
	if err != nil {
		w.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		w.Fatalf("notify: http %d", res.StatusCode)
	}
}

func (w *world) pay(token, gameID string, n int) payment {
	w.Helper()
	p := w.open(token, gameID, n)
	w.charge(p)
	w.notify(p)
	return p
}

func (w *world) get(url string) string {
	w.Helper()
	res, err := http.Get(url)
	if err != nil {
		w.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return string(body)
}

func (w *world) game(id string) (g game) {
	w.Helper()
	w.must("", "GET", "/games/"+id, nil, &g)
	return g
}

func (w *world) refundOf(p payment) (reason, status string) {
	w.Helper()
	var both string
	w.scan(&both, `select coalesce((select reason || ' ' || status from refunds where payment_id = $1), 'none none')`, p.ID)
	reason, status, _ = strings.Cut(both, " ")
	return reason, status
}

func (w *world) wantRefund(p payment, reason, status string) {
	w.Helper()
	if r, s := w.refundOf(p); r != reason || s != status {
		w.Fatalf("refund: %s %s, want %s %s", r, s, reason, status)
	}
}

// Scenario 1: six payments, one confirmed booking.
func TestSixPaymentsConfirmOneBooking(t *testing.T) {
	w := newWorld(t)
	players := w.players(6)
	g := w.create(players[0], 6)
	for i, p := range players {
		if got := w.game(g.ID); got.Status != "funding" {
			t.Fatalf("before payment %d: %s", i+1, got.Status)
		}
		w.pay(p, g.ID, i+1)
	}
	if got := w.game(g.ID); got.Status != "confirmed" || got.count("paid") != 6 {
		t.Fatalf("%s, %d paid", got.Status, got.count("paid"))
	}
	var bookings int
	w.scan(&bookings, `select count(*) from bookings where field_id = $1 and status = 'confirmed'`, w.field)
	if bookings != 1 {
		t.Fatalf("%d confirmed bookings", bookings)
	}
}

// Scenario 2: one of six paid, the deadline passes, the slot is free and the
// share goes back.
func TestShortfallFreesTheSlotAndRefunds(t *testing.T) {
	w := newWorld(t)
	players := w.players(2)
	g := w.create(players[0], 6)
	p := w.pay(players[0], g.ID, 1)
	w.exec(`update rooms set deadline = now() where id = $1`, g.ID)

	ctx := context.Background()
	if err := booking.Settle(ctx, w.db, g.ID); err != nil {
		t.Fatal(err)
	}
	w.wantRefund(p, "expired", "pending")
	if err := w.pays.RefundDue(ctx); err != nil {
		t.Fatal(err)
	}
	w.wantRefund(p, "expired", "done")
	if op := w.bank.Get(w.invoice(p.ID)); op.Status != "REFUND" || op.Refunds != 1 {
		t.Fatalf("at the bank: %+v", op)
	}
	if got := w.create(players[1], 6); got.Status != "funding" {
		t.Fatalf("the slot isn't free: %+v", got)
	}
}

// Scenario 3, first half: the same success delivered again and again, at once.
func TestRepeatedSuccessCountsOnce(t *testing.T) {
	w := newWorld(t)
	me := w.player("Игрок")
	g := w.create(me, 6)
	p := w.open(me, g.ID, 1)
	w.charge(p)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { w.notify(p) })
	}
	wg.Wait()
	if got := w.game(g.ID); got.count("paid") != 1 {
		t.Fatalf("%d paid", got.count("paid"))
	}
	w.wantRefund(p, "none", "none")
	if page := w.get(p.URL + "/done"); !strings.Contains(page, "место ваше") {
		t.Fatal(page)
	}
	if page := w.get(p.URL); strings.Contains(page, "halyk.pay(") {
		t.Fatal("offers to pay a second time")
	}
}

// Scenario 3, second half: money taken after the hold ran out goes back, and
// the place stays free.
func TestLatePaymentIsRefundedWithoutThePlace(t *testing.T) {
	w := newWorld(t)
	players := w.players(2)
	g := w.create(players[0], 6)
	p := w.open(players[1], g.ID, 2)
	w.exec(`update places set until = now() where room_id = $1 and number = 2`, g.ID)
	w.charge(p)
	w.notify(p)
	if got := w.game(g.ID); got.Places[1].State != "free" {
		t.Fatalf("place 2 is %s", got.Places[1].State)
	}
	w.wantRefund(p, "late", "pending")
	if page := w.get(p.URL + "/done"); !strings.Contains(page, "Деньги вернутся") {
		t.Fatal(page)
	}
	_ = w.pays.RefundDue(context.Background())
	w.wantRefund(p, "late", "done")
}

// Scenario 4: two people after the last place, and a manual booking over a hold.
func TestLastPlaceAndManualBookingConflict(t *testing.T) {
	w := newWorld(t)
	players := w.players(7)
	g := w.create(players[0], 6)
	for i := 1; i < 5; i++ {
		w.must(players[i], "POST", fmt.Sprintf("/games/%s/places/%d/hold", g.ID, i+1), nil, nil)
	}
	statuses := make([]int, 2)
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Go(func() { statuses[i] = w.call(players[5+i], "POST", "/games/"+g.ID+"/places/6/hold", nil, nil) })
	}
	wg.Wait()
	if statuses[0]+statuses[1] != http.StatusOK+http.StatusConflict {
		t.Fatalf("answers %v", statuses)
	}
	var out struct{ Error string }
	status := w.call(w.owner, "POST", "/biz/bookings", map[string]any{
		"fieldId": w.field, "start": w.start().Add(30 * time.Minute), "end": w.start().Add(90 * time.Minute), "kind": "manual", "note": "x",
	}, &out)
	if status != http.StatusConflict || out.Error != "slot_taken" {
		t.Fatalf("manual booking: %d %s", status, out.Error)
	}
}

// No notification at all: the worker's poll finds the charge.
func TestWorkerFindsAPaymentNobodyReported(t *testing.T) {
	w := newWorld(t)
	me := w.player("Игрок")
	g := w.create(me, 6)
	p := w.open(me, g.ID, 1)
	w.charge(p)
	w.exec(`update payments set next_check = now() where id = $1`, p.ID)
	if err := w.pays.CheckDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := w.game(g.ID); got.count("paid") != 1 {
		t.Fatalf("%d paid", got.count("paid"))
	}
}

// A refund whose answer was lost: the next try reads the status and doesn't
// send it again.
func TestRefundWithALostAnswerIsNotRepeated(t *testing.T) {
	w := newWorld(t)
	players := w.players(2)
	g := w.create(players[0], 6)
	p := w.pay(players[1], g.ID, 2)
	w.must(players[1], "POST", "/games/"+g.ID+"/places/2/leave", nil, nil)

	ctx := context.Background()
	w.bank.LoseAnswers(1)
	if err := w.pays.RefundDue(ctx); err == nil {
		t.Fatal("the lost answer went unnoticed")
	}
	w.wantRefund(p, "left", "pending")
	w.exec(`update refunds set next_try = now() where payment_id = $1`, p.ID)
	if err := w.pays.RefundDue(ctx); err != nil {
		t.Fatal(err)
	}
	w.wantRefund(p, "left", "done")
	if op := w.bank.Get(w.invoice(p.ID)); op.Refunds != 1 {
		t.Fatalf("refunded %d times", op.Refunds)
	}
}

// A refund the bank keeps refusing ends up with the operator.
func TestRefusedRefundGoesToReview(t *testing.T) {
	w := newWorld(t)
	players := w.players(2)
	g := w.create(players[0], 6)
	p := w.pay(players[1], g.ID, 2)
	w.must(players[1], "POST", "/games/"+g.ID+"/places/2/leave", nil, nil)
	w.bank.Pay(w.invoice(p.ID), 1, "NEW")
	for range 8 {
		w.wantRefund(p, "left", "pending")
		w.exec(`update refunds set next_try = now() where payment_id = $1`, p.ID)
		_ = w.pays.RefundDue(context.Background())
	}
	w.wantRefund(p, "left", "review")
}

func TestWrongAmountIsNotCredited(t *testing.T) {
	w := newWorld(t)
	me := w.player("Игрок")
	g := w.create(me, 6)
	p := w.open(me, g.ID, 1)
	w.bank.Pay(w.invoice(p.ID), 1, "CHARGE")
	w.notify(p)
	if got := w.game(g.ID); got.count("paid") != 0 {
		t.Fatal("credited a charge of another amount")
	}
	var status string
	w.scan(&status, `select status from payments where id = $1`, p.ID)
	if status != "review" {
		t.Fatalf("payment is %s", status)
	}
}

// After the bank's refusal the same hold gets a new attempt. If both charges
// go through in the end, one buys the place and the other goes back.
func TestRefusalOpensANewAttempt(t *testing.T) {
	w := newWorld(t)
	me := w.player("Игрок")
	g := w.create(me, 6)
	first := w.open(me, g.ID, 1)
	if again := w.open(me, g.ID, 1); again.ID != first.ID {
		t.Fatal("a new attempt while the first is open")
	}
	w.bank.Pay(w.invoice(first.ID), float64(first.Amount)/100, "FAILED")
	if page := w.get(first.URL + "/done"); !strings.Contains(page, "не провёл") {
		t.Fatal(page)
	}
	second := w.pay(me, g.ID, 1)
	if second.ID == first.ID {
		t.Fatal("the refused attempt was reused")
	}
	w.charge(first)
	w.notify(first)
	w.wantRefund(second, "none", "none")
	w.wantRefund(first, "late", "pending")
}

// After a day the checks stop: an attempt nobody paid is closed, a hold the
// bank still keeps goes to the operator.
func TestAbandonedAttemptsAreClosed(t *testing.T) {
	w := newWorld(t)
	players := w.players(2)
	g := w.create(players[0], 6)
	left, held := w.open(players[0], g.ID, 1), w.open(players[1], g.ID, 2)
	w.bank.Pay(w.invoice(held.ID), float64(held.Amount)/100, "AUTH")
	w.exec(`update payments set next_check = now(), created_at = now() - interval '25 hours' where id in ($1, $2)`, left.ID, held.ID)
	if err := w.pays.CheckDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{left.ID: "failed", held.ID: "review"} {
		var got string
		w.scan(&got, `select status || coalesce(next_check::text, '') from payments where id = $1`, id)
		if got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}
}

func TestWaitingListOverHTTP(t *testing.T) {
	w := newWorld(t)
	players := w.players(6)
	waiter, stranger := w.player("Ждёт"), w.player("Мимо")
	g := w.create(players[0], 6)
	var paid []payment
	if status := w.call(waiter, "POST", "/games/"+g.ID+"/waitlist", nil, nil); status != http.StatusConflict {
		t.Fatalf("joined with places free: %d", status)
	}
	for i, p := range players {
		paid = append(paid, w.pay(p, g.ID, i+1))
	}
	w.must(waiter, "POST", "/games/"+g.ID+"/waitlist", nil, nil)
	var mine []game
	w.must(waiter, "GET", "/me/games", nil, &mine)
	if len(mine) != 1 || len(mine[0].Waiting) != 1 {
		t.Fatalf("my games: %+v", mine)
	}

	w.must(players[2], "POST", "/games/"+g.ID+"/places/3/leave", nil, nil)
	if got := w.game(g.ID).Places[2]; !got.Leaving || got.OpenAt == nil {
		t.Fatalf("left place: %+v", got)
	}
	var out struct{ Error string }
	if w.call(stranger, "POST", "/games/"+g.ID+"/places/3/hold", nil, &out); out.Error != "waitlist_first" {
		t.Fatalf("stranger got %q", out.Error)
	}
	w.pay(waiter, g.ID, 3)
	got := w.game(g.ID)
	if got.Status != "confirmed" || got.Places[2].Player.Name != "Ждёт" || len(got.Waiting) != 0 {
		t.Fatalf("after replacement: %+v", got)
	}
	w.wantRefund(paid[2], "replaced", "pending")

	w.must(stranger, "POST", "/games/"+g.ID+"/waitlist", nil, nil)
	w.must(stranger, "DELETE", "/games/"+g.ID+"/waitlist", nil, nil)
	if got := w.game(g.ID); len(got.Waiting) != 0 {
		t.Fatalf("waiting %v", got.Waiting)
	}
}
