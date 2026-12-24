package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"kettik/internal/halyk"
)

// payText is what the pages around the bank's one say. Code: app language.
var payText = map[string]map[string]string{
	"ru": {
		"title": "Оплата места", "place": "kettik: место №%d, игра %s", "bank": "Открываем страницу банка…",
		"paid": "Оплата прошла, место ваше.", "late": "Время на оплату вышло. Деньги вернутся на карту полностью.",
		"failed": "Банк не провёл оплату. Вернитесь в приложение и попробуйте ещё раз.", "lapsed": "Время на оплату вышло. Вернитесь в приложение и займите место снова.",
		"checking": "Проверяем оплату. Обычно это несколько секунд.", "down": "Банк сейчас не отвечает. Попробуйте ещё раз через минуту.",
		"unknown": "Такой оплаты нет.", "back": "Можно закрыть эту страницу и вернуться в приложение.",
	},
	"kk": {
		"title": "Орын үшін төлем", "place": "kettik: №%d орын, ойын %s", "bank": "Банк бетін ашып жатырмыз…",
		"paid": "Төлем өтті, орын сіздікі.", "late": "Төлем уақыты бітті. Ақша картаңызға толық қайтарылады.",
		"failed": "Банк төлемді өткізбеді. Қосымшаға оралып, қайта көріңіз.", "lapsed": "Төлем уақыты бітті. Қосымшаға оралып, орынды қайта алыңыз.",
		"checking": "Төлемді тексеріп жатырмыз. Әдетте бірнеше секунд кетеді.", "down": "Банк қазір жауап бермей тұр. Бір минуттан кейін қайта көріңіз.",
		"unknown": "Мұндай төлем жоқ.", "back": "Бұл бетті жауып, қосымшаға оралуға болады.",
	},
	"en": {
		"title": "Pay for your place", "place": "kettik: place %d, game %s", "bank": "Opening the bank's page…",
		"paid": "Payment received, the place is yours.", "late": "Time to pay ran out. The money goes back to your card in full.",
		"failed": "The bank declined the payment. Go back to the app and try again.", "lapsed": "Time to pay ran out. Go back to the app and take a place again.",
		"checking": "Checking the payment. It usually takes a few seconds.", "down": "The bank isn't answering. Try again in a minute.",
		"unknown": "There is no such payment.", "back": "You can close this page and return to the app.",
	},
}

var halykLang = map[string]string{"ru": "rus", "kk": "kaz", "en": "eng"}

var payPage = template.Must(template.New("pay").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="3">{{end}}
<title>kettik · {{.Title}}</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-content:center;padding:24px;box-sizing:border-box;
background:#F4F6F1;color:#282C29;font:17px/1.45 system-ui,sans-serif;text-align:center}
p{margin:0 auto 8px;max-width:22em}.muted{color:#5C645D;font-size:15px}
</style></head>
<body><p role="status">{{.Text}}</p>{{if .Hint}}<p class="muted">{{.Hint}}</p>{{end}}
{{if .Order}}<script src="{{.Script}}"></script>
<script>halyk.pay({{.Order}})</script>{{end}}
</body></html>`))

type payView struct {
	Lang, Title, Text, Hint, Script string
	Refresh                         bool
	Order                           map[string]any
}

// payRoutes adds the page a player pays on and the provider's notification.
// An attempt's random id in the address is the only key to them.
func (s *Service) payRoutes(mux *http.ServeMux) {
	// The provider may be slow; answer before the server's write timeout.
	within := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			h(w, r.WithContext(ctx))
		}
	}
	mux.HandleFunc("GET /pay/{id}", within(s.payOpen))
	mux.HandleFunc("GET /pay/{id}/done", within(s.payDone))
	mux.HandleFunc("POST /pay/{id}/notify", within(s.payNotify))
}

// attempt is one payment as the pages need it.
type attempt struct {
	RoomID, HoldID, Status string
	Number                 int
	Invoice, Amount        int64
	Opened, Refunding      bool
	Start                  time.Time
}

func (s *Service) attempt(ctx context.Context, id string) (attempt, error) {
	var a attempt
	err := s.db.QueryRow(ctx, `
		select p.room_id::text, p.hold_id::text, p.status, p.number, p.invoice, p.amount, p.next_check is not null,
		       exists (select 1 from refunds f where f.payment_id = p.id), lower(b.during)
		from payments p join rooms r on r.id = p.room_id join bookings b on b.id = r.booking_id
		where p.id = $1 and p.provider = 'halyk'`, id).
		Scan(&a.RoomID, &a.HoldID, &a.Status, &a.Number, &a.Invoice, &a.Amount, &a.Opened, &a.Refunding, &a.Start)
	return a, err
}

// payOpen sends the player to the bank's page, unless the attempt is over.
func (s *Service) payOpen(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	a, err := s.attempt(ctx, id)
	if err != nil {
		s.payFail(w, r, err)
		return
	}
	if a.Opened && a.Status != "succeeded" {
		// Paid on an earlier visit? Then don't offer to pay twice.
		if err := s.pays.Check(ctx, id); err != nil {
			s.payFail(w, r, err)
			return
		}
		if a, err = s.attempt(ctx, id); err != nil {
			s.payFail(w, r, err)
			return
		}
	}
	if a.Status != "pending" {
		s.payResult(w, r, a)
		return
	}
	rooms, err := loadRooms(ctx, s.db, "where r.id = $1", a.RoomID)
	if err != nil || len(rooms) == 0 {
		s.payFail(w, r, errors.Join(err, pgx.ErrNoRows))
		return
	}
	rooms[0].settle(time.Now())
	if !rooms[0].holds(a.HoldID) {
		s.paySay(w, r, http.StatusOK, payView{Text: "lapsed"})
		return
	}
	page := s.publicURL + "/pay/" + id
	invoice := strconv.FormatInt(a.Invoice, 10)
	auth, err := s.pays.halyk.PageToken(ctx, halyk.Order{
		Invoice: invoice, Amount: a.Amount, PostLink: page + "/notify", Secret: uuid.NewString(),
	})
	if err != nil {
		s.payFail(w, r, err)
		return
	}
	// From here on the player can pay, so the worker starts asking.
	if _, err := s.db.Exec(ctx, `update payments set next_check = now() + interval '20 seconds' where id = $1 and status = 'pending'`, id); err != nil {
		s.payFail(w, r, err)
		return
	}
	lang := pageLang(r)
	done := page + "/done?lang=" + lang
	s.paySay(w, r, http.StatusOK, payView{Text: "bank", Script: s.pays.halyk.Hosts.Script, Order: map[string]any{
		"invoiceId":       invoice,
		"backLink":        done,
		"failureBackLink": done,
		"autoBackLink":    true,
		"postLink":        page + "/notify",
		"failurePostLink": page + "/notify",
		"language":        halykLang[lang],
		"description":     fmt.Sprintf(payText[lang]["place"], a.Number, a.Start.In(Local).Format("02.01 15:04")),
		"terminal":        s.pays.halyk.Terminal,
		"amount":          halyk.Tenge(a.Amount),
		"currency":        halyk.Currency,
		"auth":            json.RawMessage(auth),
	}})
}

// payDone is where the bank returns the player. Being here proves nothing, so
// it asks the provider and says what the place came to.
func (s *Service) payDone(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	if err := s.pays.Check(ctx, id); err != nil {
		s.payFail(w, r, err)
		return
	}
	a, err := s.attempt(ctx, id)
	if err != nil {
		s.payFail(w, r, err)
		return
	}
	s.payResult(w, r, a)
}

// payNotify is the provider's word that something happened. The body is not
// read: the status check that follows is what counts.
func (s *Service) payNotify(w http.ResponseWriter, r *http.Request) {
	err := s.pays.Check(r.Context(), r.PathValue("id"))
	if err != nil {
		if !isNotFound(err) {
			log.Printf("payment notification: %v", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Service) payResult(w http.ResponseWriter, r *http.Request, a attempt) {
	switch {
	case a.Status == "succeeded" && a.Refunding:
		s.paySay(w, r, http.StatusOK, payView{Text: "late", Hint: "back"})
	case a.Status == "succeeded":
		s.paySay(w, r, http.StatusOK, payView{Text: "paid", Hint: "back"})
	case a.Status == "failed":
		s.paySay(w, r, http.StatusOK, payView{Text: "failed"})
	case a.Status == "review":
		s.paySay(w, r, http.StatusOK, payView{Text: "checking", Hint: "back"})
	default:
		s.paySay(w, r, http.StatusOK, payView{Text: "checking", Hint: "back", Refresh: true})
	}
}

func (s *Service) payFail(w http.ResponseWriter, r *http.Request, err error) {
	if isNotFound(err) {
		s.paySay(w, r, http.StatusNotFound, payView{Text: "unknown"})
		return
	}
	log.Printf("payment page: %v", err)
	s.paySay(w, r, http.StatusBadGateway, payView{Text: "down"})
}

func (s *Service) paySay(w http.ResponseWriter, r *http.Request, status int, v payView) {
	v.Lang = pageLang(r)
	text := payText[v.Lang]
	v.Title, v.Text, v.Hint = text["title"], text[v.Text], text[v.Hint]
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store") // the page carries a payment token
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	if err := payPage.Execute(w, v); err != nil {
		log.Printf("payment page: %v", err)
	}
}

func pageLang(r *http.Request) string {
	if l := r.URL.Query().Get("lang"); payText[l] != nil {
		return l
	}
	return "ru"
}
