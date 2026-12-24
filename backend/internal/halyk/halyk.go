// Package halyk talks to Halyk ePay (epayment.kz/docs): a token for its payment
// page, the status of an invoice, and full refunds. Money is in tiyn here and
// in tenge on the wire.
package halyk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Hosts are ePay's addresses; test and live differ in more than the domain.
type Hosts struct {
	OAuth     string // + /oauth2/token
	Status    string // + /check-status/payment/transaction/{invoice}
	Operation string // + /operation/{id}/refund
	Script    string // the payment page's library
}

var (
	Test = Hosts{
		OAuth:     "https://test-epay-oauth.epayment.kz",
		Status:    "https://test-epay-api.epayment.kz",
		Operation: "https://testepay.homebank.kz/api",
		Script:    "https://test-epay.epayment.kz/payform/payment-api.js",
	}
	Live = Hosts{
		OAuth:     "https://epay-oauth.homebank.kz",
		Status:    "https://epay-api.homebank.kz",
		Operation: "https://epay-api.homebank.kz",
		Script:    "https://epay.homebank.kz/payform/payment-api.js",
	}
)

// At puts every service on one host, for the emulator in halyktest.
func At(base string) Hosts {
	return Hosts{OAuth: base, Status: base, Operation: base, Script: base + "/payform/payment-api.js"}
}

const Currency = "KZT"

type Client struct {
	Hosts    Hosts
	ClientID string
	Secret   string
	Terminal string
	HTTP     *http.Client
}

func New(hosts Hosts, clientID, secret, terminal string) *Client {
	return &Client{hosts, clientID, secret, terminal, &http.Client{Timeout: 10 * time.Second}}
}

// Order is one payment attempt.
type Order struct {
	Invoice  string
	Amount   int64 // tiyn
	PostLink string
	Secret   string // ePay echoes it in the notification
}

// PageToken returns ePay's whole token answer: the payment page takes it as is.
func (c *Client) PageToken(ctx context.Context, o Order) (json.RawMessage, error) {
	return c.token(ctx, url.Values{
		"invoiceID":       {o.Invoice},
		"amount":          {strconv.FormatFloat(Tenge(o.Amount), 'f', -1, 64)},
		"currency":        {Currency},
		"postLink":        {o.PostLink},
		"failurePostLink": {o.PostLink},
		"secret_hash":     {o.Secret},
	})
}

func (c *Client) token(ctx context.Context, form url.Values) (json.RawMessage, error) {
	form.Set("grant_type", "client_credentials")
	form.Set("scope", "payment")
	form.Set("client_id", c.ClientID)
	form.Set("client_secret", c.Secret)
	form.Set("terminal", c.Terminal)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Hosts.OAuth+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.do(req, "token")
}

// State is what an invoice came to.
type State int

const (
	Pending  State = iota // not paid yet
	Held                  // money may be tied up: a hold, or an operation in progress
	Charged               // money taken
	Refunded              // money taken and given back
	Released              // a hold on the card was lifted: no money taken
	Failed                // the bank said no
)

type Charge struct {
	State   State
	Name    string // ePay's own status, for logs and the operator
	ID      string // the operation to refund
	Invoice string
	Amount  int64 // tiyn
	// Who was paid and in what.
	Terminal, Currency string
}

// Status asks ePay about an invoice. An invoice nobody has paid yet is Pending.
func (c *Client) Status(ctx context.Context, invoice string) (Charge, error) {
	var res struct {
		ResultCode    json.RawMessage
		ResultMessage string
		Transaction   *struct {
			ID, InvoiceID, StatusName, TerminalID, Currency string
			Amount                                          float64
		}
	}
	if err := c.authorized(ctx, http.MethodGet, c.Hosts.Status+"/check-status/payment/transaction/"+url.PathEscape(invoice), &res); err != nil {
		return Charge{}, err
	}
	switch code := strings.Trim(string(res.ResultCode), `"`); code {
	case "100":
	case "101":
		return Charge{State: Failed, Name: "101 " + res.ResultMessage}, nil
	case "102": // no such invoice: nobody has paid it yet
		return Charge{State: Pending, Name: "102 " + res.ResultMessage}, nil
	case "107": // in progress
		return Charge{State: Held, Name: "107 " + res.ResultMessage}, nil
	default: // 103 error, 104/106/109 a wrong terminal
		return Charge{}, fmt.Errorf("halyk status: %s %s", code, res.ResultMessage)
	}
	t := res.Transaction
	if t == nil {
		return Charge{}, fmt.Errorf("halyk status: no transaction for invoice %s", invoice)
	}
	ch := Charge{
		Name: t.StatusName, ID: t.ID, Invoice: t.InvoiceID, Amount: int64(math.Round(t.Amount * 100)),
		Terminal: t.TerminalID, Currency: t.Currency,
	}
	switch t.StatusName {
	case "CHARGE":
		ch.State = Charged
	case "REFUND":
		ch.State = Refunded
	case "CANCEL", "CANCEL_OLD":
		ch.State = Released
	case "FAILED", "REJECT":
		ch.State = Failed
	case "AUTH":
		// A two-step terminal's hold. kettik needs a one-step terminal, ePay's
		// default: it never confirms holds.
		ch.State = Held
	default: // NEW, FINGERPRINT, 3D: the player is on the way
		ch.State = Pending
	}
	return ch, nil
}

// Refund returns the whole charge. On any error the outcome is unknown until
// Status says otherwise.
func (c *Client) Refund(ctx context.Context, chargeID string) error {
	return c.authorized(ctx, http.MethodPost, c.Hosts.Operation+"/operation/"+url.PathEscape(chargeID)+"/refund", nil)
}

func (c *Client) authorized(ctx context.Context, method, to string, out any) error {
	raw, err := c.token(ctx, url.Values{})
	if err != nil {
		return err
	}
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(raw, &token); err != nil || token.AccessToken == "" {
		return fmt.Errorf("halyk token: no access_token in the answer")
	}
	req, err := http.NewRequestWithContext(ctx, method, to, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	body, err := c.do(req, method+" "+req.URL.Path)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("halyk %s: %w", req.URL.Path, err)
	}
	return nil
}

func (c *Client) do(req *http.Request, what string) ([]byte, error) {
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("halyk %s: %w", what, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("halyk %s: %w", what, err)
	}
	if res.StatusCode != http.StatusOK {
		// The answer to a token request may repeat the secret, so it stays out of the log.
		return nil, fmt.Errorf("halyk %s: http %d", what, res.StatusCode)
	}
	return body, nil
}

func Tenge(tiyn int64) float64 { return float64(tiyn) / 100 }

// FromEnv reads HALYK_CLIENT_ID, HALYK_CLIENT_SECRET and HALYK_TERMINAL, or
// returns nil when none is set. ePay's test hosts are the default; HALYK_LIVE=1
// takes real money, and HALYK_URL points at the emulator.
func FromEnv() (*Client, error) {
	id, secret, terminal := os.Getenv("HALYK_CLIENT_ID"), os.Getenv("HALYK_CLIENT_SECRET"), os.Getenv("HALYK_TERMINAL")
	if id == "" && secret == "" && terminal == "" {
		return nil, nil
	}
	if id == "" || secret == "" || terminal == "" {
		return nil, errors.New("set all of HALYK_CLIENT_ID, HALYK_CLIENT_SECRET and HALYK_TERMINAL, or none")
	}
	hosts := Test
	if base := os.Getenv("HALYK_URL"); base != "" {
		hosts = At(base)
	} else if os.Getenv("HALYK_LIVE") == "1" {
		hosts = Live
	}
	return New(hosts, id, secret, terminal), nil
}
