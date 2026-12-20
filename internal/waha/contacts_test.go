package waha

import (
	"bytes"
	"context"
	"encoding/json"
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
		if r.URL.Path == "/api/sessions/negozio" || r.URL.Path == "/api/sessions/altra" {
			_, _ = io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		switch r.URL.Path {
		case "/api/sessions/negozio", "/api/sessions/altra":
			_, _ = io.WriteString(w, `{"me":{"id":"phone"}}`)
		case "/api/contacts/all":
			contacts.Add(1)
			if fail != nil && fail.Load() {
				http.Error(w, "boom", 500)
				return
			}
			if sess := r.URL.Query().Get("session"); sess != "negozio" && sess != "altra" {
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

func TestNameParticipants(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	b := &ContactBook{}
	msgs := []Message{
		{From: "123@g.us", Participant: "111@c.us"},
		{From: "123@g.us", Participant: "222@c.us"},
		{From: "123@g.us", Participant: "999@c.us"},
		{From: "123@g.us", To: "111@c.us", FromMe: true, Participant: "111@c.us"},
		{From: "111@c.us", Participant: "111@c.us"},
	}
	b.NameParticipants(context.Background(), c, msgs)
	if msgs[0].ParticipantName != "Mario Rossi" || msgs[1].ParticipantName != "Solo Push" || msgs[2].ParticipantName != "" || msgs[3].ParticipantName != "" || msgs[4].ParticipantName != "" {
		t.Fatalf("nomi partecipanti inattesi: %+v", msgs)
	}
	if calls.Load() != 1 {
		t.Fatalf("chiamate rubrica: %d", calls.Load())
	}
}

func TestNameParticipantsSkipsBookWithoutGroups(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	b := &ContactBook{}
	b.NameParticipants(context.Background(), c, []Message{{From: "111@c.us", Participant: "111@c.us"}})
	if calls.Load() != 0 {
		t.Fatalf("rubrica caricata %d volte", calls.Load())
	}
}

func TestNamePayload(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	b := &ContactBook{}
	in := json.RawMessage(`{"from":"123@g.us","fromMe":false,"participant":"111@c.us","timestamp":1764640000123}`)
	out := b.NamePayload(context.Background(), c, "message.any", in)
	var got map[string]any
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["participantName"] != "Mario Rossi" || got["timestamp"].(json.Number).String() != "1764640000123" {
		t.Fatalf("payload arricchito inatteso: %s", out)
	}
	plain := json.RawMessage(`{ "from":"111@c.us", "fromMe":false, "participant":"111@c.us" }`)
	group := json.RawMessage(`{"from":"123@g.us","fromMe":false,"participant":"111@c.us"}`)
	for _, item := range []struct {
		event string
		input json.RawMessage
	}{
		{event: "message", input: plain},
		{event: "presence.update", input: group},
	} {
		got := b.NamePayload(context.Background(), c, item.event, item.input)
		if !bytes.Equal(got, item.input) {
			t.Fatalf("payload modificato per %s: %s", item.event, got)
		}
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

// Una lettura vecchia che fallisce non sovrascrive una lettura nuova riuscita.
func TestLoadStaleFailureKeepsNewerBook(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{})
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" || r.URL.Path == "/api/sessions/altra" {
			_, _ = io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		if r.URL.Path != "/api/contacts/all" {
			_, _ = io.WriteString(w, `{"lid":"x@lid","pn":null}`)
			return
		}
		if calls.Add(1) == 1 { // la prima si blocca e poi fallisce
			close(started)
			<-release
			http.Error(w, "boom", 500)
			return
		}
		_, _ = io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	var b ContactBook
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.NameChats(context.Background(), c, nil, []ChatSummary{{ID: "111@c.us"}})
	}()
	<-started
	b.NameChats(context.Background(), c, nil, []ChatSummary{{ID: "111@c.us"}}) // riesce
	close(release)
	<-done
	chats := []ChatSummary{{ID: "111@c.us"}}
	b.NameChats(context.Background(), c, nil, chats)
	if chats[0].Name != "Mario Rossi" {
		t.Errorf("rubrica buona sovrascritta dal fallimento: %q", chats[0].Name)
	}
}

func lidCalls(t *testing.T, fail bool) (*Client, *atomic.Int32) {
	var lidReqs atomic.Int32
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" || r.URL.Path == "/api/sessions/altra" {
			_, _ = io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		switch r.URL.Path {
		case "/api/contacts/all":
			if fail {
				http.Error(w, "boom", 500)
				return
			}
			_, _ = io.WriteString(w, bookJSON)
		case "/api/negozio/lids/" + url.PathEscape("999@lid"):
			lidReqs.Add(1)
			_, _ = io.WriteString(w, `{"lid":"999@lid","pn":"444@c.us"}`)
		default:
			lidReqs.Add(1)
			_, _ = io.WriteString(w, `{"lid":"x@lid","pn":null}`)
		}
	}).WithSession("negozio")
	return c, &lidReqs
}

func TestNameChatsNoLIDLookupWithoutBook(t *testing.T) {
	c, lidReqs := lidCalls(t, true)
	var b ContactBook
	var lids LIDResolver
	chats := []ChatSummary{{ID: "999@lid", Name: "overview"}, {ID: "998@lid"}}
	b.NameChats(context.Background(), c, &lids, chats)
	if n := lidReqs.Load(); n != 0 {
		t.Errorf("%d richieste /lids/ con la rubrica vuota, volevo 0", n)
	}
	if chats[0].Name != "overview" {
		t.Errorf("nome: %q", chats[0].Name)
	}
}

func TestNameChatsCanceledContextDoesNotPoisonLIDs(t *testing.T) {
	c, lidReqs := lidCalls(t, false)
	var b ContactBook
	var lids LIDResolver
	b.load(context.Background(), c) // rubrica in cache
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	chats := []ChatSummary{{ID: "999@lid", Name: "overview lid"}}
	b.NameChats(ctx, c, &lids, chats)
	if chats[0].Name != "overview lid" || lidReqs.Load() != 0 {
		t.Errorf("nome %q, richieste LID %d", chats[0].Name, lidReqs.Load())
	}
	if got := lids.Resolve(context.Background(), c, "999@lid"); got != "444@c.us" {
		t.Errorf("cache LID avvelenata: %q", got)
	}
}

func TestForgetDropsOldNamesEvenIfWAHAFails(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	c := bookServer(t, &calls, &fail)
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	b.NameChats(context.Background(), c, nil, []ChatSummary{{ID: "111@c.us"}})
	fail.Store(true)
	b.Forget("negozio")
	chats := []ChatSummary{{ID: "111@c.us", Name: "overview"}}
	b.NameChats(context.Background(), c, nil, chats)
	if chats[0].Name != "overview" {
		t.Errorf("nomi vecchi tornati dopo Forget: %q", chats[0].Name)
	}
	// Un'altra sessione non viene toccata: la sua rubrica resta in cache e risolve i nomi.
	fail.Store(false)
	other := c.WithSession("altra")
	resolve := func(when string) {
		t.Helper()
		got := []ChatSummary{{ID: "111@c.us"}}
		b.NameChats(context.Background(), other, nil, got)
		if got[0].Name != "Mario Rossi" {
			t.Errorf("%s: sessione altra: nome %q, volevo \"Mario Rossi\"", when, got[0].Name)
		}
	}
	resolve("prima di Forget")
	b.Forget("negozio")
	before := calls.Load()
	resolve("dopo Forget")
	if calls.Load() != before {
		t.Errorf("Forget ha toccato un'altra sessione")
	}
}

func TestForgetIgnoresInFlightLoad(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{})
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" || r.URL.Path == "/api/sessions/altra" {
			_, _ = io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		_, _ = io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	var b ContactBook
	old := []ChatSummary{{ID: "111@c.us", Name: "overview"}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.NameChats(context.Background(), c, nil, old)
	}()
	<-started
	b.Forget("negozio")
	close(release)
	<-done
	if old[0].Name != "overview" {
		t.Errorf("la lettura in volo ha dato nomi dopo Forget: %q", old[0].Name)
	}
	n := calls.Load()
	chats := []ChatSummary{{ID: "111@c.us"}}
	b.NameChats(context.Background(), c, nil, chats)
	if calls.Load() != n+1 || chats[0].Name != "Mario Rossi" {
		t.Errorf("la cache è stata ripopolata dalla lettura vecchia: letture %d->%d, nome %q", n, calls.Load(), chats[0].Name)
	}
}

func TestContactBookPhoneChange(t *testing.T) {
	var phone atomic.Int32
	var fail atomic.Bool
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" {
			if phone.Load() == 0 {
				io.WriteString(w, `{"me":{"id":"old"}}`)
			} else {
				io.WriteString(w, `{"me":{"id":"new"}}`)
			}
			return
		}
		if fail.Load() {
			http.Error(w, "unavailable", 500)
			return
		}
		io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	var b ContactBook
	old := []ChatSummary{{ID: "111@c.us"}}
	b.NameChats(context.Background(), c, nil, old)
	if old[0].Name != "Mario Rossi" {
		t.Fatalf("initial name %q", old[0].Name)
	}
	phone.Store(1)
	fail.Store(true)
	fresh := []ChatSummary{{ID: "111@c.us", Name: "overview"}}
	b.NameChats(context.Background(), c, nil, fresh)
	if fresh[0].Name != "overview" {
		t.Fatalf("previous phone leaked: %q", fresh[0].Name)
	}
}

func TestPhoneChangeDiscardsInFlightBook(t *testing.T) {
	var phone atomic.Int32
	var calls atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" {
			if phone.Load() == 0 {
				io.WriteString(w, `{"me":{"id":"old"}}`)
			} else {
				io.WriteString(w, `{"me":{"id":"new"}}`)
			}
			return
		}
		if calls.Add(1) == 1 {
			close(started)
			<-release
			io.WriteString(w, `[{"id":"111@c.us","name":"old private"}]`)
			return
		}
		io.WriteString(w, `[{"id":"111@c.us","name":"new private"}]`)
	}).WithSession("negozio")
	var b ContactBook
	old := []ChatSummary{{ID: "111@c.us", Name: "overview"}}
	done := make(chan struct{})
	go func() { defer close(done); b.NameChats(context.Background(), c, nil, old) }()
	<-started
	phone.Store(1)
	fresh := []ChatSummary{{ID: "111@c.us"}}
	b.NameChats(context.Background(), c, nil, fresh)
	close(release)
	<-done
	if old[0].Name != "overview" || fresh[0].Name != "new private" {
		t.Fatalf("old=%+v new=%+v", old, fresh)
	}
	again := []ChatSummary{{ID: "111@c.us"}}
	b.NameChats(context.Background(), c, nil, again)
	if again[0].Name != "new private" || calls.Load() != 2 {
		t.Fatalf("new cache lost: %+v calls=%d", again, calls.Load())
	}
}

func TestIdentityFailureCooldown(t *testing.T) {
	var calls atomic.Int32
	var slow atomic.Bool
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" || r.URL.Path == "/api/sessions/altra" {
			calls.Add(1)
			if slow.Load() && r.URL.Path == "/api/sessions/negozio" {
				<-r.Context().Done()
				return
			}
			io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	if b.ParticipantName(context.Background(), c, "111@c.us") != "Mario Rossi" {
		t.Fatal("warm book")
	}
	slow.Store(true)
	started := time.Now()
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "" {
		t.Fatal("unverified name", got)
	}
	if time.Since(started) > time.Second {
		t.Fatal("identity lookup exceeded latency bound")
	}
	n := calls.Load()
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "" || calls.Load() != n {
		t.Fatal("cooldown did not fail closed")
	}
	if got := b.ParticipantName(context.Background(), c.WithSession("altra"), "111@c.us"); got != "Mario Rossi" {
		t.Fatal("other session blocked")
	}
	slow.Store(false)
	now = now.Add(identityRetryAfter)
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" {
		t.Fatal("retry failed")
	}
	slow.Store(true)
	b.ParticipantName(context.Background(), c, "111@c.us")
	slow.Store(false)
	b.Forget("negozio")
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" {
		t.Fatal("Forget retained cooldown")
	}
}

func TestContactsTimeoutKeepsVerifiedStaleBook(t *testing.T) {
	var timeout atomic.Bool
	var calls atomic.Int32
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" {
			io.WriteString(w, `{"me":{"id":"phone"}}`)
			return
		}
		calls.Add(1)
		if timeout.Load() {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	b.ParticipantName(context.Background(), c, "111@c.us")
	now = now.Add(contactsTTL)
	timeout.Store(true)
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" {
		t.Fatal("timeout lost verified stale book", got)
	}
	n := calls.Load()
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" || calls.Load() != n {
		t.Fatal("contacts retry cooldown missing")
	}
}

func TestShortCallerDeadlineKeepsVerifiedStaleBook(t *testing.T) {
	var timeout atomic.Bool
	var calls atomic.Int32
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" {
			io.WriteString(w, `{"me":{"id":"A"}}`)
			return
		}
		calls.Add(1)
		if timeout.Load() {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, bookJSON)
	}).WithSession("negozio")
	now := time.Now()
	b := ContactBook{now: func() time.Time { return now }}
	b.ParticipantName(context.Background(), c, "111@c.us")
	now = now.Add(contactsTTL)
	timeout.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if got := b.ParticipantName(ctx, c, "111@c.us"); got != "Mario Rossi" {
		t.Fatalf("lost fallback: %q", got)
	}
	n := calls.Load()
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" || calls.Load() != n {
		t.Fatal("retry missing")
	}
}

func TestConcurrentPhoneABAInvalidatesGeneration(t *testing.T) {
	var infos, contacts atomic.Int32
	started1, started2 := make(chan struct{}), make(chan struct{})
	release1, release2 := make(chan struct{}), make(chan struct{})
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sessions/negozio" {
			if infos.Add(1) == 3 {
				io.WriteString(w, `{"me":{"id":"B"}}`)
			} else {
				io.WriteString(w, `{"me":{"id":"A"}}`)
			}
			return
		}
		if contacts.Add(1) == 1 {
			close(started1)
			<-release1
		} else {
			close(started2)
			<-release2
		}
		io.WriteString(w, `[{"id":"111@c.us","name":"private B"}]`)
	}).WithSession("negozio")
	b := ContactBook{owners: map[string]string{"negozio": "A"}}
	done1, done2 := make(chan string, 1), make(chan string, 1)
	go func() { done1 <- b.ParticipantName(context.Background(), c, "111@c.us") }()
	<-started1
	go func() { done2 <- b.ParticipantName(context.Background(), c, "111@c.us") }()
	<-started2
	close(release1)
	if got := <-done1; got != "" {
		t.Fatal("B mismatch used", got)
	}
	close(release2)
	if got := <-done2; got != "" {
		t.Fatal("ABA published B names into A", got)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries["negozio"] != nil {
		t.Fatal("ABA polluted cache")
	}
}

func TestNameChatsInvalidatedWhileResolvingLID(t *testing.T) {
	testNameChatsInvalidatedWhileResolvingLID(t, false)
}

func TestNameChatsConcurrentInvalidationWhileResolvingLID(t *testing.T) {
	testNameChatsInvalidatedWhileResolvingLID(t, true)
}

func testNameChatsInvalidatedWhileResolvingLID(t *testing.T, concurrent bool) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var changed atomic.Bool
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/sessions/negozio":
			if changed.Load() {
				io.WriteString(w, `{"me":{"id":"B"}}`)
			} else {
				io.WriteString(w, `{"me":{"id":"A"}}`)
			}
		case "/api/contacts/all":
			io.WriteString(w, bookJSON)
		default:
			close(entered)
			<-release
			io.WriteString(w, `{"lid":"999@lid","pn":"444@c.us"}`)
		}
	}).WithSession("negozio")
	var b ContactBook
	var lids LIDResolver
	chats := []ChatSummary{{ID: "111@c.us", Name: "overview first"}, {ID: "999@lid", Name: "overview lid"}}
	done := make(chan struct{})
	go func() { b.NameChats(context.Background(), c, &lids, chats); close(done) }()
	<-entered
	changed.Store(true)
	if concurrent {
		b.ParticipantName(context.Background(), c, "111@c.us")
	}
	close(release)
	<-done
	if chats[0].Name != "overview first" || chats[1].Name != "overview lid" {
		t.Fatalf("invalidated names applied: %+v", chats)
	}
}

func TestNoContactBudgetDoesNotCacheFailure(t *testing.T) {
	var calls atomic.Int32
	c := bookServer(t, &calls, nil)
	var b ContactBook
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	b.ParticipantName(ctx, c, "111@c.us")
	if calls.Load() != 0 {
		t.Fatal("contacts attempted without budget")
	}
	if got := b.ParticipantName(context.Background(), c, "111@c.us"); got != "Mario Rossi" || calls.Load() != 1 {
		t.Fatal("budget failure cached", got)
	}
}

func TestIdentityFailureInvalidatesInFlightGeneration(t *testing.T) {
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 500) }).WithSession("negozio")
	var b ContactBook
	_, _ = b.identity(context.Background(), c, 0)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen[c.Session] == 0 || !b.clock().Before(b.retry[c.Session]) {
		t.Fatal("failure did not revoke in-flight readers")
	}
}
