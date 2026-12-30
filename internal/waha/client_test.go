package waha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Le fixture in testdata/ sono sintetiche (vedi testdata/README.md).

type recorded struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Body                   []byte
}

func (r recorded) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("corpo non JSON %q: %v", r.Body, err)
	}
	return m
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// serve avvia un server finto che registra l'ultima richiesta e risponde
// con status e body; restituisce il client (chiave "secret", sessione "negozio").
func serve(t *testing.T, status int, body []byte) (*Client, *recorded) {
	t.Helper()
	rec := &recorded{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*rec = recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone(), b}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "secret", "negozio"), rec
}

func checkCommon(t *testing.T, rec *recorded, method, path, query string, hasBody bool) {
	t.Helper()
	if rec.Method != method || rec.Path != path || rec.RawQuery != query {
		t.Errorf("richiesta %s %s?%s, voluto %s %s?%s", rec.Method, rec.Path, rec.RawQuery, method, path, query)
	}
	if got := rec.Header.Get("X-Api-Key"); got != "secret" {
		t.Errorf("X-Api-Key = %q", got)
	}
	if got := rec.Header.Get("Accept"); got != "application/json" {
		t.Errorf("Accept = %q", got)
	}
	ct := rec.Header.Get("Content-Type")
	if hasBody && ct != "application/json" {
		t.Errorf("Content-Type = %q, voluto application/json", ct)
	}
	if !hasBody && (ct != "" || len(rec.Body) != 0) {
		t.Errorf("nessun corpo atteso, Content-Type=%q corpo=%q", ct, rec.Body)
	}
}

func TestSessionInfo(t *testing.T) {
	raw := fixture(t, "session_info.json")
	c, rec := serve(t, 200, raw)
	got, err := c.SessionInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "GET", "/api/sessions/negozio", "", false)
	var want SessionInfo
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*got, want) || got.Status != "WORKING" || got.Engine.Engine != "GOWS" || got.Me == nil || got.Me.ID == "" {
		t.Fatalf("got %+v", got)
	}
}

func TestSessionInfoEscapesSessionName(t *testing.T) {
	c, rec := serve(t, 200, []byte(`{}`))
	c.Session = "a b/c"
	if _, err := c.SessionInfo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec.Path != "/api/sessions/a%20b%2Fc" {
		t.Errorf("path %q", rec.Path)
	}
}

func TestStartSession(t *testing.T) {
	c, rec := serve(t, 201, []byte(`{"name":"negozio","status":"STARTING"}`))
	if err := c.StartSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "POST", "/api/sessions/negozio/start", "", false)
}

func TestQR(t *testing.T) {
	raw := fixture(t, "auth_qr.json")
	c, rec := serve(t, 200, raw)
	mime, data, err := c.QR(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "GET", "/api/negozio/auth/qr", "format=image", false)
	var want map[string]string
	_ = json.Unmarshal(raw, &want)
	if mime != want["mimetype"] || data != want["data"] || mime == "" || data == "" {
		t.Fatalf("got %q %q", mime, data)
	}
}

func TestChatsOverview(t *testing.T) {
	raw := fixture(t, "chats_overview.json")
	c, rec := serve(t, 200, raw)
	got, err := c.ChatsOverview(context.Background(), 20, 40)
	if err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "GET", "/api/negozio/chats/overview", "limit=20&offset=40", false)
	var want []map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || len(got) < 2 {
		t.Fatalf("got %d chat, volute %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].ID != w["id"] || got[i].Name != w["name"] {
			t.Errorf("chat %d: %+v", i, got[i])
		}
	}
	// Il grezzo di lastMessage si conserva; null o assente resta "null".
	var lm map[string]any
	if err := json.Unmarshal(got[0].LastMessage, &lm); err != nil || lm["id"] != want[0]["lastMessage"].(map[string]any)["id"] {
		t.Errorf("lastMessage %s: %v", got[0].LastMessage, err)
	}
	if got[1].Picture != "" || string(got[1].LastMessage) != "null" {
		t.Errorf("chat senza foto/ultimo messaggio: %+v", got[1])
	}
}

func TestMessages(t *testing.T) {
	raw := fixture(t, "messages.json")
	c, rec := serve(t, 200, raw)
	chat := "123@c.us/x y"
	got, err := c.Messages(context.Background(), chat, 50)
	if err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "GET", "/api/negozio/chats/123@c.us%2Fx%20y/messages", "downloadMedia=false&limit=50", false)
	var want []map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || len(got) < 2 {
		t.Fatalf("got %d messaggi, voluti %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w["id"] || g.From != w["from"] || g.To != w["to"] || g.Body != w["body"] ||
			g.FromMe != w["fromMe"] || g.HasMedia != w["hasMedia"] || g.AckName != w["ackName"] {
			t.Errorf("messaggio %d: %+v", i, g)
		}
	}
	if got[0].Participant == "" || len(got[0].Media) == 0 || len(got[0].ReplyTo) == 0 {
		t.Errorf("campi opzionali persi: %+v", got[0])
	}
	if got[1].Participant != "" || len(got[1].Media) != 0 {
		t.Errorf("campi opzionali inventati: %+v", got[1])
	}
}

func TestSendText(t *testing.T) {
	raw := fixture(t, "send_text.json")
	c, rec := serve(t, 201, raw)
	got, err := c.SendText(context.Background(), "123@c.us", "ciao", "")
	if err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "POST", "/api/sendText", "", true)
	want := map[string]any{"session": "negozio", "chatId": "123@c.us", "text": "ciao"}
	if b := rec.json(t); !reflect.DeepEqual(b, want) {
		t.Errorf("corpo %v, voluto %v", b, want)
	}
	var wm map[string]any
	_ = json.Unmarshal(raw, &wm)
	if got.ID != wm["id"] || !got.FromMe || got.ID == "" {
		t.Errorf("risposta %+v", got)
	}
}

func TestSendTextReply(t *testing.T) {
	c, rec := serve(t, 201, fixture(t, "send_text.json"))
	if _, err := c.SendText(context.Background(), "123@c.us", "sì", "false_123@c.us_ABC"); err != nil {
		t.Fatal(err)
	}
	b := rec.json(t)
	if b["reply_to"] != "false_123@c.us_ABC" || b["text"] != "sì" {
		t.Errorf("corpo %v", b)
	}
}

func TestSendSeen(t *testing.T) {
	c, rec := serve(t, 201, []byte(`{}`))
	if err := c.SendSeen(context.Background(), "123@c.us"); err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "POST", "/api/sendSeen", "", true)
	if b := rec.json(t); !reflect.DeepEqual(b, map[string]any{"session": "negozio", "chatId": "123@c.us"}) {
		t.Errorf("corpo %v", b)
	}
}

func TestTyping(t *testing.T) {
	for on, path := range map[bool]string{true: "/api/startTyping", false: "/api/stopTyping"} {
		c, rec := serve(t, 201, nil)
		if err := c.Typing(context.Background(), "123@c.us", on); err != nil {
			t.Fatal(err)
		}
		checkCommon(t, rec, "POST", path, "", true)
		if b := rec.json(t); !reflect.DeepEqual(b, map[string]any{"session": "negozio", "chatId": "123@c.us"}) {
			t.Errorf("on=%v corpo %v", on, b)
		}
	}
}

func TestSetPresence(t *testing.T) {
	c, rec := serve(t, 201, []byte(`{}`))
	if err := c.SetPresence(context.Background(), "online"); err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "POST", "/api/negozio/presence", "", true)
	if b := rec.json(t); !reflect.DeepEqual(b, map[string]any{"presence": "online"}) {
		t.Errorf("corpo %v", b)
	}
}

func TestNoAPIKeyOmitsHeader(t *testing.T) {
	c, rec := serve(t, 200, []byte(`{}`))
	c.APIKey = ""
	if _, err := c.SessionInfo(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := rec.Header["X-Api-Key"]; ok {
		t.Error("X-Api-Key non va mandato senza chiave")
	}
}

func TestNewTrimsBaseURL(t *testing.T) {
	if c := New("http://h:3000//", "", "s"); c.BaseURL != "http://h:3000" {
		t.Errorf("BaseURL %q", c.BaseURL)
	}
}

// calls elenca ogni metodo del client con una chiamata di prova.
func calls(c *Client) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"SessionInfo":   func() error { _, err := c.SessionInfo(ctx); return err },
		"StartSession":  func() error { return c.StartSession(ctx) },
		"QR":            func() error { _, _, err := c.QR(ctx); return err },
		"ChatsOverview": func() error { _, err := c.ChatsOverview(ctx, 1, 0); return err },
		"Messages":      func() error { _, err := c.Messages(ctx, "1@c.us", 1); return err },
		"SendText":      func() error { _, err := c.SendText(ctx, "1@c.us", "x", ""); return err },
		"SendSeen":      func() error { return c.SendSeen(ctx, "1@c.us") },
		"Typing":        func() error { return c.Typing(ctx, "1@c.us", true) },
		"SetPresence":   func() error { return c.SetPresence(ctx, "offline") },
	}
}

func TestHTTPErrors(t *testing.T) {
	for _, status := range []int{400, 401, 404, 422, 500, 503} {
		body := fmt.Sprintf(`{"message":"boom","statusCode":%d}`, status)
		c, _ := serve(t, status, []byte("  "+body+"\n"))
		for name, call := range calls(c) {
			err := call()
			var ae *APIError
			if !errors.As(err, &ae) {
				t.Errorf("%s/%d: errore %v, voluto *APIError", name, status, err)
				continue
			}
			if ae.Status != status || ae.Body != body || ae.Path == "" || ae.Method == "" ||
				!strings.Contains(ae.Error(), fmt.Sprintf("HTTP %d: ", status)) {
				t.Errorf("%s/%d: %+v", name, status, ae)
			}
		}
	}
}

func TestMalformedJSON(t *testing.T) {
	c, _ := serve(t, 200, []byte(`{"id": `))
	// Solo i metodi che decodificano una risposta.
	for _, name := range []string{"SessionInfo", "QR", "ChatsOverview", "Messages", "SendText"} {
		if err := calls(c)[name](); err == nil {
			t.Errorf("%s: JSON malformato accettato", name)
		} else if errors.As(err, new(*APIError)) {
			t.Errorf("%s: JSON malformato non è un errore HTTP: %v", name, err)
		}
	}
}

func TestWrongJSONShape(t *testing.T) {
	c, _ := serve(t, 200, []byte(`{"not":"an array"}`))
	if _, err := c.ChatsOverview(context.Background(), 1, 0); err == nil {
		t.Error("oggetto al posto dell'array accettato")
	}
	if _, err := c.Messages(context.Background(), "1@c.us", 1); err == nil {
		t.Error("oggetto al posto dell'array accettato")
	}
}

func TestEmptyBodyOnCommands(t *testing.T) {
	c, _ := serve(t, 201, nil)
	for _, name := range []string{"StartSession", "SendSeen", "Typing", "SetPresence"} {
		if err := calls(c)[name](); err != nil {
			t.Errorf("%s con corpo vuoto: %v", name, err)
		}
	}
}

func TestContextCancelled(t *testing.T) {
	c, _ := serve(t, 200, []byte(`{}`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.SessionInfo(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

func TestSubscribePresence(t *testing.T) {
	c, rec := serve(t, 201, []byte(`{}`))
	if err := c.SubscribePresence(context.Background(), "123@c.us"); err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "POST", "/api/negozio/presence/123@c.us/subscribe", "", false)
}

func TestMessagesPage(t *testing.T) {
	c, rec := serve(t, 200, fixture(t, "messages.json"))
	if _, err := c.MessagesPage(context.Background(), "123@c.us", 50, 100); err != nil {
		t.Fatal(err)
	}
	checkCommon(t, rec, "GET", "/api/negozio/chats/123@c.us/messages", "downloadMedia=false&limit=50&offset=100", false)
}

func TestLocalHTTPDirect(t *testing.T) {
	for _, host := range []string{"LOCALHOST", "localhost", "127.0.0.1", "[::1]", "192.168.10.190", "[fd12::1]"} {
		c := New("http://"+host+":3000", "test", "one")
		for _, client := range []*Client{c, c.keyClient(), c.WithSession("*")} {
			tr, ok := client.HTTP.Transport.(*http.Transport)
			if !ok || tr.Proxy != nil {
				t.Fatalf("proxy abilitato per %s", host)
			}
		}
	}
	if New("https://example.org", "test", "one").HTTP.Transport != nil {
		t.Fatal("trasporto HTTPS modificato")
	}
}

func TestWebSocketUsesClientTransport(t *testing.T) {
	c := New("http://localhost:3000", "test", "one")
	called := false
	tr := directTransport.Clone()
	sentinel := errors.New("stop test")
	tr.DialContext = func(context.Context, string, string) (net.Conn, error) { called = true; return nil, sentinel }
	c.HTTP.Transport = tr
	err := c.listenOnce(t.Context(), "ws://localhost:3000/ws", nil, nil)
	if !called || !errors.Is(err, sentinel) {
		t.Fatalf("trasporto WebSocket inatteso: %v", err)
	}
}

func TestSendTextIDOnly(t *testing.T) {
	c, _ := serve(t, 201, []byte(`{"id":"abc"}`))
	m, err := c.SendText(context.Background(), "123@c.us", "ciao", "")
	if err != nil || m.ID != "abc" || !m.FromMe || m.To != "123@c.us" || m.Body != "ciao" || m.Timestamp <= 0 {
		t.Fatalf("messaggio %+v, errore %v", m, err)
	}
}
