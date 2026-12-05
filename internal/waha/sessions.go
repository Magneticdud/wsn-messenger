package waha

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Dalla 2026.6.1 WAHA Core gestisce più sessioni (prima solo "default"):
// una per numero di telefono, tutte sullo stesso server e con la stessa chiave.

var sessionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,54}$`)

// ValidSessionName dice se name va bene come nome di sessione: lettere,
// cifre, "-" e "_". WAHA ne usa il nome anche per cartelle e URL.
func ValidSessionName(name string) bool { return sessionName.MatchString(name) }

// WithSession restituisce una copia del client che lavora sulla sessione name.
// "*" vale solo per il WebSocket degli eventi.
func (c *Client) WithSession(name string) *Client {
	cp := *c
	cp.Session = name
	return &cp
}

// Sessions elenca tutte le sessioni del server, anche quelle ferme.
func (c *Client) Sessions(ctx context.Context) ([]SessionInfo, error) {
	var out []SessionInfo
	err := c.do(ctx, http.MethodGet, "/api/sessions", url.Values{"all": {"true"}}, nil, &out)
	return out, err
}

// CreateSession crea la sessione del client e la avvia subito.
func (c *Client) CreateSession(ctx context.Context) error {
	if !ValidSessionName(c.Session) {
		return fmt.Errorf("nome di sessione non valido: %q (lettere, cifre, - e _)", c.Session)
	}
	body := map[string]any{"name": c.Session, "start": true}
	return c.do(ctx, http.MethodPost, "/api/sessions", nil, body, nil)
}

// EnsureStarted avvia la sessione, creandola se sul server non esiste ancora.
func (c *Client) EnsureStarted(ctx context.Context) error {
	err := c.StartSession(ctx)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return c.CreateSession(ctx)
	}
	return err
}

// NormalizePhone riduce un numero scritto a mano alle sole cifre con il
// prefisso internazionale, come lo vuole WAHA: "+39 333 123 4567" e
// "0039 333-1234567" diventano "393331234567".
func NormalizePhone(s string) (string, error) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' || r == ' ' || r == '-' || r == '.' || r == '(' || r == ')':
		default:
			return "", fmt.Errorf("carattere non valido nel numero: %q", r)
		}
	}
	n := strings.TrimPrefix(b.String(), "00")
	if len(n) < 8 || len(n) > 15 {
		return "", errors.New("il numero deve avere il prefisso internazionale, es. +39 333 1234567")
	}
	return n, nil
}

// RequestCode chiede il codice di abbinamento da digitare sul telefono
// (Dispositivi collegati → Collega con numero di telefono), alternativo al QR.
// La sessione deve essere in SCAN_QR_CODE.
func (c *Client) RequestCode(ctx context.Context, phone string) (string, error) {
	n, err := NormalizePhone(phone)
	if err != nil {
		return "", err
	}
	var out struct {
		Code string `json:"code"`
	}
	if err := c.do(ctx, http.MethodPost, c.sp("/api/%s/auth/request-code"), nil, map[string]string{"phoneNumber": n}, &out); err != nil {
		return "", err
	}
	if out.Code == "" {
		return "", errors.New("WAHA non ha restituito un codice")
	}
	return out.Code, nil
}
