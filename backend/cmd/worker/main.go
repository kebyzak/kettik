// worker saves what time does to rooms: expired holds, missed deadlines with
// their refunds, and replacements that ran out. Reads settle rooms in memory
// too, so the worker only has to keep the stored state and the calendar right.
// It also asks the provider about open payments and sends the queued refunds.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"kettik/internal/booking"
	"kettik/internal/halyk"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	url := os.Getenv("DATABASE_URL")
	if url == "" {
		url = "postgres://kettik:kettik@localhost:5432/kettik"
	}
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	bank, err := halyk.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	pays := booking.NewPayments(db, bank)
	// Apart from the rooms: a slow bank must not hold up deadlines.
	go every(ctx, func() {
		if err := errors.Join(pays.CheckDue(ctx), pays.RefundDue(ctx)); err != nil && ctx.Err() == nil {
			log.Printf("payments: %v", err)
		}
	})
	every(ctx, func() {
		ids, err := booking.Due(ctx, db)
		if err != nil && ctx.Err() == nil {
			log.Printf("due: %v", err)
		}
		for _, id := range ids {
			if err := booking.Settle(ctx, db, id); err != nil {
				log.Printf("settle %s: %v", id, err)
			}
		}
	})
}

// every runs fn now and then 5 s after each run started, until ctx ends.
func every(ctx context.Context, fn func()) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		fn()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
