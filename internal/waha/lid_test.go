package waha

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

// lidServer conosce un solo LID; conta le richieste per verificare la cache.
func lidServer(t *testing.T, calls *atomic.Int32) *Client {
	return fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/api/negozio/lids/801@lid":
			_, _ = io.WriteString(w, `{"lid":"801@lid","pn":"393331234567@c.us"}`)
		default:
			_, _ = io.WriteString(w, `{"lid":"x@lid","pn":null}`)
		}
	}).WithSession("negozio")
}

func TestResolveCachesKnownLIDs(t *testing.T) {
	var calls atomic.Int32
	c := lidServer(t, &calls)
	var r LIDResolver
	for range 3 {
		if got := r.Resolve(context.Background(), c, "801@lid"); got != "393331234567@c.us" {
			t.Fatalf("got %q", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("want 1 call, got %d", calls.Load())
	}
	// Sconosciuto: resta il LID, e per un po' non si richiede.
	for range 3 {
		if got := r.Resolve(context.Background(), c, "999@lid"); got != "999@lid" {
			t.Fatalf("got %q", got)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("unknown LID should be asked once, got %d calls in total", calls.Load())
	}
}

func TestPhoneMessages(t *testing.T) {
	var calls atomic.Int32
	c := lidServer(t, &calls)
	var r LIDResolver
	msgs := []Message{
		{From: "801@lid", To: "39000@c.us"},
		{From: "39000@c.us", To: "801@lid", FromMe: true},
		{From: "grp@g.us", Participant: "801@lid"},
	}
	r.PhoneMessages(context.Background(), c, msgs)
	if calls.Load() != 1 {
		t.Fatalf("one distinct LID should cost one call, got %d", calls.Load())
	}
	if msgs[0].From != "393331234567@c.us" || msgs[1].To != "393331234567@c.us" || msgs[2].Participant != "393331234567@c.us" {
		t.Fatalf("got %+v", msgs)
	}
	if msgs[2].From != "grp@g.us" || msgs[0].To != "39000@c.us" {
		t.Fatalf("non-LID fields changed: %+v", msgs)
	}
}

func TestPhonePayload(t *testing.T) {
	var calls atomic.Int32
	c := lidServer(t, &calls)
	var r LIDResolver
	ctx := context.Background()

	// Messaggio: cambiano from/to, non l'id del messaggio né il resto.
	in := json.RawMessage(`{"id":"false_801@lid_ABC","timestamp":1764640000123,"from":"801@lid","to":"39000@c.us","body":"ciao","_data":{"Info":{"Sender":"801@lid"}}}`)
	var got map[string]any
	if err := json.Unmarshal(r.PhonePayload(ctx, c, "message", in), &got); err != nil {
		t.Fatal(err)
	}
	if got["from"] != "393331234567@c.us" || got["id"] != "false_801@lid_ABC" || got["body"] != "ciao" {
		t.Fatalf("got %v", got)
	}
	if !strings.Contains(string(r.PhonePayload(ctx, c, "message", in)), `"timestamp":1764640000123`) {
		t.Fatal("timestamp changed")
	}

	// presence.update: id e presences[].participant.
	pres := json.RawMessage(`{"id":"801@lid","presences":[{"participant":"801@lid","lastKnownPresence":"typing"}]}`)
	if s := string(r.PhonePayload(ctx, c, "presence.update", pres)); strings.Contains(s, "@lid") {
		t.Fatalf("LID left in %s", s)
	}

	// Senza LID il payload torna identico, senza chiamate.
	before := calls.Load()
	plain := json.RawMessage(`{"from":"39000@c.us"}`)
	if string(r.PhonePayload(ctx, c, "message", plain)) != string(plain) || calls.Load() != before {
		t.Fatal("payload without LIDs should pass through untouched")
	}
}
