package waha

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"syscall"
)

// KeyInfo non contiene il segreto restituito da GET /api/keys.
type KeyInfo struct {
	ID      string          `json:"id"`
	Session string          `json:"session"`
	Admin   bool            `json:"isAdmin"`
	Active  bool            `json:"isActive"`
	Actions map[string]bool `json:"actions"`
}

// Non seguire redirect con X-Api-Key e non propagare corpi di errore
// che potrebbero contenere le credenziali.
func (c *Client) keyClient() *Client {
	cp := *c
	h := *c.HTTP
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cp.HTTP = &h
	return &cp
}

// ErrKeyNotSent indica che il trasporto non ha ottenuto una connessione per il POST.
var ErrKeyNotSent = errors.New("richiesta chiave WAHA non inviata")

// Solo messaggi prefissati: gli errori originali possono contenere URL o segreti.
func keyError(err error) error {
	var api *APIError
	if errors.As(err, &api) {
		return fmt.Errorf("WAHA %s %s: HTTP %d", api.Method, api.Path, api.Status)
	}
	var dns *net.DNSError
	var op *net.OpError
	var network net.Error
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var host x509.HostnameError
	var record tls.RecordHeaderError
	switch {
	case errors.As(err, &unknown):
		return errors.New("TLS: autorità del certificato WAHA non attendibile")
	case errors.As(err, &host):
		return errors.New("TLS: il certificato non è valido per il nome o IP del server WAHA")
	case errors.As(err, &cert):
		return errors.New("TLS: verifica del certificato WAHA fallita")
	case errors.As(err, &record):
		return errors.New("TLS: verifica che la porta WAHA supporti HTTPS")
	case errors.As(err, &dns):
		return errors.New("DNS: impossibile risolvere il nome del server WAHA")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("connessione a WAHA rifiutata: controlla indirizzo e porta")
	case errors.As(err, &network) && network.Timeout():
		return errors.New("tempo di attesa per WAHA scaduto")
	case errors.As(err, &op):
		// Su TCP Go espone gli alert remoti come tipo privato crypto/tls.alert.
		if op.Err.Error() == "tls: unrecognized name" {
			return errors.New("TLS: nome server non riconosciuto (SNI). Usa il dominio configurato sul proxy")
		}
		if strings.HasPrefix(op.Err.Error(), "tls:") {
			return errors.New("connessione TLS a WAHA fallita")
		}
		return errors.New("connessione a WAHA fallita")
	}
	return errors.New("richiesta chiavi WAHA fallita o risposta non valida")
}

func (c *Client) Keys(ctx context.Context) ([]KeyInfo, error) {
	var keys []KeyInfo
	if err := c.keyClient().do(ctx, http.MethodGet, "/api/keys", nil, nil, &keys); err != nil {
		return nil, keyError(err)
	}
	if keys == nil {
		return nil, errors.New("elenco chiavi WAHA mancante")
	}
	return keys, nil
}

// CreateSessionKey emette una chiave per un dispositivo. In caso di
// errore dopo l'emissione restituisce solo l'ID per la revoca.
func (c *Client) CreateSessionKey(ctx context.Context) (id, key string, err error) {
	if !ValidSessionName(c.Session) || c.APIKey == "" {
		return "", "", errors.New("servono sessione valida e chiave admin")
	}
	client := c.keyClient()
	actions := map[string]bool{"read": true, "send": true, "control": true, "setting": false, "app": false, "delete": false}
	body := map[string]any{"session": c.Session, "isAdmin": false, "isActive": true, "actions": actions}
	var result struct {
		KeyInfo
		Admin *bool  `json:"isAdmin"`
		Key   string `json:"key"`
	}
	var connected atomic.Bool
	postCtx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	})
	if err := client.do(postCtx, http.MethodPost, "/api/keys", nil, body, &result); err != nil {
		if !connected.Load() && (client.HTTP.Transport == nil || client.HTTP.Transport == directTransport) {
			return "", "", fmt.Errorf("%w: %w", ErrKeyNotSent, keyError(err))
		}
		return result.ID, "", keyError(err)
	}
	if result.ID == "" || result.Key == "" || result.Key == c.APIKey || result.Session != c.Session || result.Admin == nil || *result.Admin || !result.Active {
		return result.ID, "", errors.New("chiave WAHA non valida per la sessione")
	}
	if len(result.Actions) != len(actions) {
		return result.ID, "", errors.New("insieme di permessi WAHA inatteso")
	}
	for name, want := range actions {
		if got, ok := result.Actions[name]; !ok || got != want {
			return result.ID, "", errors.New("permessi WAHA diversi da quelli richiesti")
		}
	}
	client.APIKey = result.Key
	sessions, err := client.Sessions(ctx)
	if err != nil {
		return result.ID, "", keyError(err)
	}
	if len(sessions) != 1 || sessions[0].Name != c.Session {
		return result.ID, "", errors.New("la chiave deve vedere solo la sessione richiesta")
	}
	return result.ID, result.Key, nil
}
