package booking

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"kettik/internal/auth"
	"kettik/internal/web"
)

// Same limits as mobile/lib/features/create/create_screen.dart.
const (
	minSize = 6
	maxSize = 22
)

var durations = map[time.Duration]bool{60 * time.Minute: true, 90 * time.Minute: true, 120 * time.Minute: true}

type Service struct {
	db        *pgxpool.Pool
	auth      *auth.Service
	pays      *Payments
	publicURL string // this API as the player's browser and the provider reach it
}

func New(db *pgxpool.Pool, a *auth.Service, pays *Payments, publicURL string) *Service {
	return &Service{db: db, auth: a, pays: pays, publicURL: publicURL}
}

// Routes adds the player API. dev also adds a fake provider that marks payments
// paid, for work without Halyk ePay.
func (s *Service) Routes(mux *http.ServeMux, dev bool) {
	mux.HandleFunc("GET /venues", s.venues)
	mux.HandleFunc("GET /fields/{id}/slots", s.slots)
	mux.HandleFunc("GET /games", s.feed)
	mux.HandleFunc("GET /games/{id}", s.game)
	mux.HandleFunc("GET /g/{id}", s.invite)
	mux.HandleFunc("POST /games", s.auth.Require(s.create))
	mux.HandleFunc("GET /me/games", s.auth.Require(s.myGames))
	mux.HandleFunc("POST /games/{id}/places/{n}/hold", s.auth.Require(s.act((*room).hold)))
	mux.HandleFunc("DELETE /games/{id}/places/{n}/hold", s.auth.Require(s.act((*room).release)))
	mux.HandleFunc("POST /games/{id}/places/{n}/leave", s.auth.Require(s.act((*room).leave)))
	mux.HandleFunc("POST /games/{id}/places/{n}/stay", s.auth.Require(s.act((*room).stay)))
	mux.HandleFunc("POST /games/{id}/waitlist", s.auth.Require(s.onRoom((*room).wait)))
	mux.HandleFunc("DELETE /games/{id}/waitlist", s.auth.Require(s.onRoom(func(rm *room, me string, t time.Time) error {
		rm.settle(t)
		rm.quit(me)
		return nil
	})))
	switch {
	case s.pays.halyk != nil:
		s.payRoutes(mux)
		mux.HandleFunc("POST /games/{id}/places/{n}/pay", s.auth.Require(s.pay))
	case dev:
		mux.HandleFunc("POST /games/{id}/places/{n}/pay", s.auth.Require(s.pay))
		mux.HandleFunc("POST /dev/payments/{id}/succeed", s.devSucceed)
	}
}

// venues lists venues with the fields that have tariffs: a field without them never opens.
func (s *Service) venues(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		select v.id::text, v.name, v.address,
		       json_agg(json_build_object('id', f.id, 'name', f.name) order by f.name)
		from venues v join fields f on f.venue_id = v.id
		where exists (select 1 from tariffs t where t.field_id = f.id)
		group by v.id order by v.name`)
	if err != nil {
		web.Internal(w, err)
		return
	}
	type venue struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Address string `json:"address"`
		Fields  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"fields"`
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (venue, error) {
		var v venue
		err := row.Scan(&v.ID, &v.Name, &v.Address, &v.Fields)
		return v, err
	})
	if err != nil {
		web.Internal(w, err)
		return
	}
	web.WriteJSON(w, http.StatusOK, list)
}

// slots lists the starts on a local date (YYYY-MM-DD) where a game of the
// given minutes fits: the field is open by its tariffs, the time is free and
// funding can still run. Each comes with its rent.
func (s *Service) slots(w http.ResponseWriter, r *http.Request) {
	day, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("date"), Local)
	minutes, err2 := strconv.Atoi(r.URL.Query().Get("minutes"))
	length := time.Duration(minutes) * time.Minute
	if err != nil || err2 != nil || !durations[length] {
		web.Fail(w, http.StatusBadRequest, "bad_range", nil)
		return
	}
	ctx := r.Context()
	fieldID := r.PathValue("id")
	tariffs, err := LoadTariffs(ctx, s.db, fieldID)
	if err != nil {
		s.fail(w, err)
		return
	}
	next := day.AddDate(0, 0, 1)
	rows, err := s.db.Query(ctx, `
		select lower(during), upper(during) from bookings
		where field_id = $1 and status in ('held', 'confirmed') and during && tstzrange($2, $3)`,
		fieldID, day, next.Add(length))
	if err != nil {
		s.fail(w, err)
		return
	}
	type span struct{ Start, End time.Time }
	busy, err := pgx.CollectRows(rows, pgx.RowToStructByPos[span])
	if err != nil {
		web.Internal(w, err)
		return
	}
	type slot struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
		Rent  int64     `json:"rent"` // tenge
	}
	list := []slot{}
	now := time.Now()
	for start := day; start.Before(next); start = start.Add(Step) {
		end := start.Add(length)
		if !now.Before(fundingDeadline(now, start)) {
			continue
		}
		price, open := rent(tariffs, start, end)
		taken := false
		for _, b := range busy {
			taken = taken || (b.Start.Before(end) && start.Before(b.End))
		}
		if open && !taken {
			list = append(list, slot{start, end, price})
		}
	}
	web.WriteJSON(w, http.StatusOK, list)
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	me, ok := named(w, r)
	if !ok {
		return
	}
	var in struct {
		FieldID    string
		Start, End time.Time
		Size       int
		Teams      int
		Level      string
	}
	if !web.ReadJSON(w, r, &in) {
		return
	}
	if !durations[in.End.Sub(in.Start)] || !OnGrid(in.Start) || in.Size < minSize || in.Size > maxSize ||
		(in.Teams != 2 && in.Teams != 3) || in.Size < 2*in.Teams ||
		(in.Level != "casual" && in.Level != "middle" && in.Level != "strong") {
		web.Fail(w, http.StatusBadRequest, "bad_game", nil)
		return
	}
	ctx := r.Context()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		web.Internal(w, err)
		return
	}
	defer tx.Rollback(ctx)

	tariffs, err := LoadTariffs(ctx, tx, in.FieldID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var t time.Time
	if err := tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&t); err != nil {
		web.Internal(w, err)
		return
	}
	deadline := fundingDeadline(t, in.Start)
	if !t.Before(deadline) {
		s.reject(w, tooLate)
		return
	}
	// The rent is fixed now; later tariff changes don't touch this room.
	rentTenge, open := rent(tariffs, in.Start, in.End)
	if !open {
		s.reject(w, closed)
		return
	}

	var bookingID, roomID string
	err = tx.QueryRow(ctx, `
		insert into bookings (field_id, during, status) values ($1, tstzrange($2, $3), 'held') returning id::text`,
		in.FieldID, in.Start, in.End).Scan(&bookingID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23P01" {
		s.reject(w, slotTaken)
		return
	}
	if err != nil {
		web.Internal(w, err)
		return
	}
	err = tx.QueryRow(ctx, `
		insert into rooms (booking_id, organizer_id, rent, teams, level, created_at, deadline)
		values ($1, $2, $3, $4, $5, $6, $7) returning id::text`,
		bookingID, me, rentTenge*100, in.Teams, in.Level, t, deadline).Scan(&roomID)
	if err != nil {
		web.Internal(w, err)
		return
	}
	for i, share := range splitRent(rentTenge, in.Size) {
		if _, err := tx.Exec(ctx, `insert into places (room_id, number, share) values ($1, $2, $3)`, roomID, i+1, share*100); err != nil {
			web.Internal(w, err)
			return
		}
	}
	// The organizer reserves place 1 and pays for it like everyone else.
	rm, _, err := lockRoom(ctx, tx, roomID)
	if err == nil {
		err = rm.hold(1, me, t)
	}
	if err == nil {
		err = saveRoom(ctx, tx, rm)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		web.Internal(w, err)
		return
	}
	s.writeGame(w, r.Context(), roomID, http.StatusCreated)
}

func (s *Service) feed(w http.ResponseWriter, r *http.Request) {
	rooms, err := loadRooms(r.Context(), s.db, `
		where b.status in ('held', 'confirmed') and lower(b.during) > now()
		order by lower(b.during) limit 200`)
	if err != nil {
		web.Internal(w, err)
		return
	}
	t := time.Now()
	var open []*room
	for _, rm := range rooms {
		rm.settle(t)
		if rm.Status == held || rm.seeksReplacement() {
			open = append(open, rm)
		}
	}
	s.writeGames(w, r.Context(), open)
}

func (s *Service) myGames(w http.ResponseWriter, r *http.Request) {
	rooms, err := loadRooms(r.Context(), s.db, `
		where exists (select 1 from places p where p.room_id = r.id and $1 in (p.player_id, p.repl_player_id))
		   or exists (select 1 from waitlist w where w.room_id = r.id and w.player_id = $1)
		order by lower(b.during) desc limit 100`, auth.Me(r.Context()).ID)
	if err != nil {
		web.Internal(w, err)
		return
	}
	t := time.Now()
	for _, rm := range rooms {
		rm.settle(t)
	}
	s.writeGames(w, r.Context(), rooms)
}

func (s *Service) game(w http.ResponseWriter, r *http.Request) {
	s.writeGame(w, r.Context(), r.PathValue("id"), http.StatusOK)
}

// act runs one place rule for the signed-in player and answers the game.
func (s *Service) act(rule func(*room, int, string, time.Time) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil {
			s.reject(w, notFound)
			return
		}
		s.onRoom(func(rm *room, me string, t time.Time) error { return rule(rm, n, me, t) })(w, r)
	}
}

// onRoom is act for a rule about the whole game.
func (s *Service) onRoom(rule func(*room, string, time.Time) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		me, ok := named(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		err := change(r.Context(), s.db, id, func(_ pgx.Tx, rm *room, t time.Time) error {
			return rule(rm, me, t)
		})
		if err != nil {
			s.fail(w, err)
			return
		}
		s.writeGame(w, r.Context(), id, http.StatusOK)
	}
}

// pay opens the payment attempt for the player's reservation, or returns the
// one already open. A new attempt opens only after a confirmed failure.
func (s *Service) pay(w http.ResponseWriter, r *http.Request) {
	me, ok := named(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		s.reject(w, notFound)
		return
	}
	id := r.PathValue("id")
	var payment struct {
		ID     string `json:"id"`
		Amount int64  `json:"amount"` // tiyn
		Status string `json:"status"`
		URL    string `json:"url,omitempty"` // the page to pay on; none with the fake provider
	}
	provider := "fake" // only with DEV=1: otherwise there is no pay route
	if s.pays.halyk != nil {
		provider = "halyk"
	}
	err = change(r.Context(), s.db, id, func(tx pgx.Tx, rm *room, t time.Time) error {
		holdID, share, err := rm.holdOf(n, me, t)
		if err != nil {
			return err
		}
		ctx := r.Context()
		// The booking row lock serializes attempts for the same hold.
		err = tx.QueryRow(ctx, `
			select id::text, amount, status from payments
			where hold_id = $1 and provider = $2 and status <> 'failed'`, holdID, provider).Scan(&payment.ID, &payment.Amount, &payment.Status)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, `
				insert into payments (room_id, number, hold_id, player_id, amount, provider, invoice)
				values ($1, $2, $3, $4, $5, $6, case when $6 = 'halyk' then nextval('payment_invoices') end)
				returning id::text, amount, status`,
				rm.ID, n, holdID, me, share, provider).Scan(&payment.ID, &payment.Amount, &payment.Status)
		}
		return err
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if provider == "halyk" {
		payment.URL = s.publicURL + "/pay/" + payment.ID
	}
	web.WriteJSON(w, http.StatusOK, payment)
}

func (s *Service) devSucceed(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var amount int64
	if err := s.db.QueryRow(r.Context(), `select amount from payments where id = $1 and provider = 'fake'`, id).Scan(&amount); err != nil {
		s.reject(w, notFound)
		return
	}
	if err := s.pays.Credit(r.Context(), id, "", amount); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func named(w http.ResponseWriter, r *http.Request) (string, bool) {
	me := auth.Me(r.Context())
	if me.Name == nil {
		web.Fail(w, http.StatusForbidden, "no_name", nil)
		return "", false
	}
	return me.ID, true
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	var rej Rejection
	switch {
	case errors.As(err, &rej):
		s.reject(w, rej)
	case isNotFound(err):
		s.reject(w, notFound)
	default:
		web.Internal(w, err)
	}
}

// isNotFound is true for no row and for a malformed uuid in the path.
func isNotFound(err error) bool {
	var pgErr *pgconn.PgError
	return errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pgErr) && pgErr.Code == "22P02"
}

func (s *Service) reject(w http.ResponseWriter, rej Rejection) {
	status := http.StatusConflict
	if rej == notFound {
		status = http.StatusNotFound
	}
	web.Fail(w, status, string(rej), nil)
}
