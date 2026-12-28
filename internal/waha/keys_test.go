package waha

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSessionKey(t *testing.T) {
	for _, mode := range []string{"ok", "admin", "extra", "unknown", "missing", "leak", "redirect", "denied"} {
		t.Run(mode, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/sessions" {
					if r.Header.Get("X-Api-Key") != "secret" || r.URL.Query().Get("all") != "true" {
						t.Error("richiesta sessioni errata")
					}
					sessions := []SessionInfo{{Name: "one"}}
					if mode == "leak" {
						sessions = append(sessions, SessionInfo{Name: "two"})
					}
					json.NewEncoder(w).Encode(sessions)
					return
				}
				if r.URL.Path != "/api/keys" || r.Method != "POST" || r.Header.Get("X-Api-Key") != "root" {
					t.Error("richiesta chiave errata")
				}
				if mode == "denied" {
					http.Error(w, "secret", 403)
					return
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/api/sessions", 302)
					return
				}
				var b KeyInfo
				if json.NewDecoder(r.Body).Decode(&b) != nil || b.Admin || !b.Active || b.Session != "one" || len(b.Actions) != 6 || !b.Actions["read"] || !b.Actions["send"] || !b.Actions["control"] || b.Actions["delete"] || b.Actions["app"] || b.Actions["setting"] {
					t.Error("permessi richiesti errati")
				}
				if mode == "missing" {
					w.Write([]byte(`{"id":"id","key":"secret","session":"one","isActive":true,"actions":{"read":true,"control":true,"send":true,"app":false,"delete":false,"setting":false}}`))
					return
				}
				if mode == "unknown" {
					b.Actions["new"] = true
				}
				b.ID = "id"
				b.Admin = mode == "admin"
				b.Actions["delete"] = mode == "extra"
				json.NewEncoder(w).Encode(struct {
					KeyInfo
					Key string `json:"key"`
				}{b, "secret"})
			}))
			defer server.Close()
			c := New(server.URL, "root", "one")
			_, key, err := c.CreateSessionKey(t.Context())
			if mode == "ok" {
				if err != nil || key != "secret" || c.APIKey != "root" {
					t.Fatal("emissione fallita", err)
				}
			} else if err == nil || key != "" || strings.Contains(err.Error(), "secret") {
				t.Fatal("risposta non sicura")
			}
		})
	}
}

// Solo su un container usa e getta: crea due sessioni e una chiave.
func TestDisposableWAHAKeys(t *testing.T) {
	base := os.Getenv("WSN_TEST_DISPOSABLE_WAHA")
	if base == "" {
		t.Skip("container WAHA non configurato")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c := New(base, os.Getenv("WSN_TEST_ADMIN"), "one")
	for _, name := range []string{"one", "two"} {
		if err := c.do(ctx, "POST", "/api/sessions", nil, map[string]any{"name": name, "start": false}, nil); err != nil {
			t.Fatal(err)
		}
	}
	id, key, err := c.CreateSessionKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := c.Keys(ctx)
	if err != nil || len(keys) != 1 || keys[0].ID != id {
		t.Fatal("elenco chiavi", err)
	}
	scoped := New(base, key, "one")
	if _, err := scoped.SessionInfo(ctx); err != nil {
		t.Fatal("accesso sessione")
	}
	for _, path := range []string{"/api/sessions/two", "/api/keys"} {
		err := scoped.do(ctx, http.MethodGet, path, nil, nil, nil)
		var api *APIError
		if !errors.As(err, &api) || (api.Status != 403 && api.Status != 401) {
			t.Fatalf("atteso 401/403 per %s", path)
		}
		t.Logf("%s: HTTP %d", path, api.Status)
	}
	u, err := scoped.WithSession("*").EventsURL("session.status")
	if err != nil {
		t.Fatal("URL WebSocket")
	}
	var first string
	err = scoped.listenOnce(ctx, u, func(e Event) {
		if e.Event == "session.status" && first == "" {
			first = e.Session
			cancel()
		}
	}, func() {
		for _, client := range []*Client{c.WithSession("two"), scoped} {
			if err := client.do(ctx, "POST", client.sp("/api/sessions/%s/start"), nil, nil, nil); err != nil {
				t.Fatal("avvio", client.Session, err)
			}
		}
	})
	if first != "one" {
		t.Fatal("prima sessione WebSocket", first, scoped.Redact(errString(err)))
	}
}

func TestKeyErrorDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{&net.DNSError{Name: "secret"}, "DNS"},
		{syscall.ECONNREFUSED, "rifiutata"},
		{context.DeadlineExceeded, "scaduto"},
		{x509.HostnameError{Host: "secret"}, "nome o IP"},
		{x509.UnknownAuthorityError{}, "non attendibile"},
		{errors.New("secret"), "risposta non valida"},
	} {
		got := keyError(&url.Error{Op: "Post", URL: "https://secret", Err: tc.cause}).Error()
		if !strings.Contains(got, tc.want) || strings.Contains(got, "secret") {
			t.Errorf("atteso %q, ottenuto %q", tc.want, got)
		}
	}
}
