package waha

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestContacts(t *testing.T) {
	raw := fixture(t, "contacts_all.json")
	c, rec := serve(t, 200, raw)
	got, err := c.Contacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// La sessione va nella query, non nel path; niente limit/offset: una lettura sola.
	checkCommon(t, rec, "GET", "/api/contacts/all", "session=negozio", false)
	if len(got) != 2 || got[0].ID != "redacted-000001" || got[0].Name != "redacted-000002" ||
		got[0].Pushname != "redacted-000003" || got[1].Name != "" || got[1].Pushname != "redacted-000005" {
		t.Errorf("contatti: %+v", got)
	}
}

// Contatti sintetici (non una registrazione di WAHA).
const bookJSON = `[
 {"id":"111@c.us","name":"Mario Rossi","pushname":"mario"},
 {"id":"222@c.us","name":"","pushname":"Solo Push"},
 {"id":"333@c.us","name":null,"pushname":""},
 {"id":"444@c.us","name":"Rubrica 444","pushname":"x"},
 {"id":"801@lid","name":"Via LID","pushname":""},
 {"id":"123@g.us","name":"Non dovrei contare","pushname":""}
]`

func bookServer(t *testing.T, contacts *atomic.Int32, fail *atomic.Bool) *Client {
	return fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/contacts/all":
			contacts.Add(1)
			if fail != nil && fail.Load() {
				http.Error(w, "boom", 500)
				return
			}
			if r.URL.Query().Get("session") != "negozio" {
				http.Error(w, "sessione", 400)
				return
			}
			_, _ = io.WriteString(w, bookJSON)
		case "/api/negozio/lids/" + url.PathEscape("999@lid"):
			_, _ = io.WriteString(w, `{"lid":"999@lid","pn":"444@c.us"}`)
		default:
			_, _ = io.WriteString(w, `{"lid":"x@lid","pn":null}`)
		}
	}).WithSession("negozio")
}

func names(chats []ChatSummary) []string {
	out := make([]string, len(chats))
	for i, c := range chats {
		out[i] = c.Name
	}
	return out
}

func TestNameChatsFallbacks(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	var b ContactBook
	var lids LIDResolver
	chats := []ChatSummary{
		{ID: "111@c.us", Name: "overview 111"},  // rubrica batte overview
		{ID: "222@c.us", Name: ""},              // solo pushname
		{ID: "222@c.us", Name: "overview 222"},  // overview batte pushname
		{ID: "333@c.us", Name: ""},              // niente: resta vuoto (numero)
		{ID: "555@c.us", Name: "solo overview"}, // non in rubrica
		{ID: "123@g.us", Name: "Gruppo"},        // i gruppi non si toccano
		{ID: "801@lid", Name: ""},               // LID presente in rubrica
		{ID: "999@lid", Name: "overview lid"},   // LID -> 444@c.us -> rubrica
	}
	b.NameChats(context.Background(), c, &lids, chats)
	want := []string{"Mario Rossi", "Solo Push", "overview 222", "", "solo overview", "Gruppo", "Via LID", "Rubrica 444"}
	for i, w := range want {
		if chats[i].Name != w {
			t.Errorf("chat %d (%s): %q, voluto %q", i, chats[i].ID, chats[i].Name, w)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d letture della rubrica, volevo 1", n)
	}
}

func TestNameChatsCachesAndExpires(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	for range 3 {
		b.NameChats(context.Background(), c, nil, []ChatSummary{{ID: "111@c.us"}})
	}
	if calls.Load() != 1 {
		t.Fatalf("cache: %d letture", calls.Load())
	}
	now = now.Add(contactsTTL + time.Second)
	b.NameChats(context.Background(), c, nil, []ChatSummary{{ID: "111@c.us"}})
	if calls.Load() != 2 {
		t.Errorf("dopo il TTL: %d letture, volevo 2", calls.Load())
	}
	// Sessioni diverse non condividono la rubrica.
	other := c.WithSession("altra")
	b.NameChats(context.Background(), other, nil, []ChatSummary{{ID: "111@c.us"}})
	if calls.Load() != 3 {
		t.Errorf("altra sessione: %d letture, volevo 3", calls.Load())
	}
}

func TestNameChatsWAHADown(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	c := bookServer(t, &calls, &fail)
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	chats := []ChatSummary{{ID: "111@c.us", Name: "overview"}, {ID: "333@c.us"}}
	b.NameChats(context.Background(), c, nil, chats)
	if got := names(chats); got[0] != "overview" || got[1] != "" {
		t.Errorf("senza rubrica: %q", got)
	}
	b.NameChats(context.Background(), c, nil, chats) // entro il ripiego: niente nuove richieste
	if calls.Load() != 1 {
		t.Errorf("%d richieste durante il ripiego, volevo 1", calls.Load())
	}
	// Torna su: dopo il ripiego si rilegge e i nomi arrivano.
	fail.Store(false)
	now = now.Add(contactsRetryAfter + time.Second)
	b.NameChats(context.Background(), c, nil, chats)
	if chats[0].Name != "Mario Rossi" {
		t.Errorf("dopo il ritorno: %q", chats[0].Name)
	}
	// Poi giù di nuovo: si tiene la rubrica vecchia.
	fail.Store(true)
	now = now.Add(contactsTTL + time.Second)
	again := []ChatSummary{{ID: "111@c.us", Name: "overview"}}
	b.NameChats(context.Background(), c, nil, again)
	if again[0].Name != "Mario Rossi" {
		t.Errorf("rubrica vecchia persa: %q", again[0].Name)
	}
}
