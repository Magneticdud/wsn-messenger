package waha

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestEventsURL(t *testing.T) {
	c := New("https://waha.example:3000/", "k3y", "default")
	got, err := c.EventsURL("*", "engine.event")
	if err != nil {
		t.Fatal(err)
	}
	want := "wss://waha.example:3000/ws?events=%2A&events=engine.event&session=default&x-api-key=k3y"
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestListenDeliversRawEvent(t *testing.T) {
	const raw = `{"id":"evt_1","timestamp":1764640000000,"event":"message","session":"default","engine":"GOWS","payload":{"body":"ciao","x":1}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("x-api-key") != "k" {
			http.Error(w, "no key", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(raw))
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := New(srv.URL, "k", "default")
	got := make(chan Event, 1)
	go c.Listen(ctx, func(ev Event) { got <- ev }, nil)

	select {
	case ev := <-got:
		if ev.Event != "message" || ev.Engine != "GOWS" || string(ev.Raw) != raw {
			t.Fatalf("evento inatteso: %+v raw=%s", ev, ev.Raw)
		}
		if !strings.Contains(string(ev.Payload), `"ciao"`) {
			t.Fatalf("payload: %s", ev.Payload)
		}
	case <-ctx.Done():
		t.Fatal("nessun evento ricevuto")
	}
}

// Gli errori di net/http contengono l'URL intero: la chiave, che sul
// WebSocket viaggia in query, non deve arrivare a log e barra di stato.
func TestListenRedactsKeyInErrors(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close() // porta chiusa: il dial fallisce con l'URL nell'errore

	const key = "s3gr3ta+/ &x"
	c := New(base, key, "*")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	states := make(chan string, 4)
	go c.Listen(ctx, func(Event) {}, func(s string) {
		if strings.HasPrefix(s, "disconnected") {
			select {
			case states <- s:
			default:
			}
		}
	})
	select {
	case s := <-states:
		if !strings.Contains(s, "***") {
			t.Fatalf("l'URL dovrebbe esserci, con la chiave mascherata: %s", s)
		}
		for _, leak := range []string{key, "s3gr3ta", url.QueryEscape(key)} {
			if strings.Contains(s, leak) {
				t.Fatalf("chiave nel messaggio di stato: %s", s)
			}
		}
	case <-ctx.Done():
		t.Fatal("nessuno stato di disconnessione")
	}
}

func TestRedactWithoutKey(t *testing.T) {
	if got := New("http://x", "", "s").Redact("niente da togliere"); got != "niente da togliere" {
		t.Fatal(got)
	}
}
