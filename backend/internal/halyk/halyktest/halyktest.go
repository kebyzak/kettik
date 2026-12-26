// Package halyktest emulates the parts of Halyk ePay that kettik uses, built
// from its documentation, for tests and local runs without the bank.
package halyktest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"

	"github.com/google/uuid"
)

const Terminal = "00000000-0000-0000-0000-00000000test"

type Operation struct {
	ID, Invoice, Status string
	Amount              float64 // tenge
	Refunds             int     // refund calls that took effect
}

type Server struct {
	mux *http.ServeMux

	mu    sync.Mutex
	ops   map[string]*Operation // the last operation by invoice
	posts map[string]string     // postLink by invoice
	lose  int
}

func New() *Server {
	s := &Server{mux: http.NewServeMux(), ops: map[string]*Operation{}, posts: map[string]string{}}
	s.mux.HandleFunc("POST /oauth2/token", s.token)
	s.mux.HandleFunc("GET /check-status/payment/transaction/{invoice}", s.status)
	s.mux.HandleFunc("POST /operation/{id}/refund", s.refund)
	s.mux.HandleFunc("GET /payform/payment-api.js", script)
	s.mux.HandleFunc("POST /emulator/pay", s.pay)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Pay records what the card came to: CHARGE, FAILED or any other ePay status.
func (s *Server) Pay(invoice string, tenge float64, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops[invoice] = &Operation{ID: uuid.NewString(), Invoice: invoice, Status: status, Amount: tenge}
}

// Get is the invoice's last operation.
func (s *Server) Get(invoice string) Operation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op := s.ops[invoice]; op != nil {
		return *op
	}
	return Operation{}
}

// LoseAnswers makes the next n refunds go through but answer 504.
func (s *Server) LoseAnswers(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lose = n
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("client_id") == "" || r.FormValue("client_secret") == "" || r.FormValue("terminal") != Terminal {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if invoice := r.FormValue("invoiceID"); invoice != "" {
		s.mu.Lock()
		s.posts[invoice] = r.FormValue("postLink")
		s.mu.Unlock()
	}
	reply(w, map[string]any{"access_token": uuid.NewString(), "expires_in": 7200, "refresh_token": "", "scope": "payment", "token_type": "Bearer"})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	op := s.Get(r.PathValue("invoice"))
	if op.ID == "" {
		reply(w, map[string]any{"resultCode": "102", "resultMessage": "Invoice not found", "transaction": nil})
		return
	}
	reply(w, map[string]any{"resultCode": "100", "resultMessage": "SUCCESS", "transaction": map[string]any{
		"id": op.ID, "invoiceID": op.Invoice, "amount": op.Amount, "currency": "KZT",
		"terminal": "98120001", "terminalID": Terminal, "statusName": op.Status,
	}})
}

func (s *Server) refund(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range s.ops {
		if op.ID == r.PathValue("id") && op.Status == "CHARGE" {
			op.Status = "REFUND"
			op.Refunds++
			if s.lose > 0 {
				s.lose--
				w.WriteHeader(http.StatusGatewayTimeout)
			}
			return
		}
	}
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 100, "message": ""})
}

// pay is the emulated page's button: it charges, then notifies kettik as ePay does.
func (s *Server) pay(w http.ResponseWriter, r *http.Request) {
	invoice, status := r.FormValue("invoice"), r.FormValue("status")
	amount, err := strconv.ParseFloat(r.FormValue("amount"), 64)
	if err != nil || invoice == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.Pay(invoice, amount, status)
	s.mu.Lock()
	post := s.posts[invoice]
	s.mu.Unlock()
	if post != "" && r.FormValue("notify") != "no" {
		if res, err := http.Post(post, "application/json", nil); err == nil {
			res.Body.Close()
		}
	}
	to := r.FormValue("back")
	if to == "" {
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func script(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write([]byte(`const base = new URL(document.currentScript.src).origin
window.halyk = { pay(o) {
  document.body.innerHTML = '<h1>Эмулятор Halyk ePay</h1><p></p>'
  document.querySelector('p').textContent = o.description + ' · ' + o.amount + ' ' + o.currency
  for (const [label, status, back] of [['Оплатить', 'CHARGE', o.backLink], ['Отказ банка', 'FAILED', o.failureBackLink]]) {
    const f = document.createElement('form')
    f.method = 'post'
    f.action = base + '/emulator/pay'
    for (const [k, v] of Object.entries({ invoice: o.invoiceId, amount: o.amount, status, back })) {
      const i = document.createElement('input')
      i.type = 'hidden'; i.name = k; i.value = v
      f.append(i)
    }
    const b = document.createElement('button')
    b.textContent = label
    f.append(b)
    document.body.append(f)
  }
} }
`))
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
