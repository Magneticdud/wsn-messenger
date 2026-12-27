package waha

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

func keyError(err error) error {
	var api *APIError
	if errors.As(err, &api) {
		return fmt.Errorf("WAHA %s %s: HTTP %d", api.Method, api.Path, api.Status)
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
	if err := client.do(ctx, http.MethodPost, "/api/keys", nil, body, &result); err != nil {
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
