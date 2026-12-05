package waha

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizePhone(t *testing.T) {
	for in, want := range map[string]string{
		"+39 333 123 4567":  "393331234567",
		"0039 333-1234567":  "393331234567",
		"(+1) 555.123.4567": "15551234567",
	} {
		got, err := NormalizePhone(in)
		if err != nil || got != want {
			t.Errorf("NormalizePhone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "333", "+39 333 abc", "1234567890123456"} {
		if got, err := NormalizePhone(bad); err == nil {
			t.Errorf("NormalizePhone(%q) = %q, want error", bad, got)
		}
	}
}

func TestValidSessionName(t *testing.T) {
	for _, ok := range []string{"default", "negozio", "num_2", "lavoro-1"} {
		if !ValidSessionName(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "*", "a b", "../x", "caffè"} {
		if ValidSessionName(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

// fakeWAHA registra le richieste e risponde con handler.
func fakeWAHA(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "k" {
			http.Error(w, "no key", http.StatusUnauthorized)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "k", "default")
}

func TestSessionsListsAll(t *testing.T) {
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" || r.URL.Query().Get("all") != "true" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, `[{"name":"negozio","status":"WORKING","engine":{"engine":"GOWS"}},{"name":"casa","status":"STOPPED"}]`)
	})
	got, err := c.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "negozio" || got[0].Engine.Engine != "GOWS" || got[1].Status != "STOPPED" {
		t.Fatalf("got %+v", got)
	}
}

func TestEnsureStartedCreatesMissingSession(t *testing.T) {
	var calls []string
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/api/sessions/casa/start":
			http.Error(w, `{"message":"Session not found"}`, http.StatusNotFound)
		case "/api/sessions":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["name"] != "casa" || body["start"] != true {
				t.Errorf("create body %v, %v", body, err)
			}
			w.WriteHeader(http.StatusCreated)
		default:
			http.NotFound(w, r)
		}
	}).WithSession("casa")
	if err := c.EnsureStarted(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1] != "POST /api/sessions" {
		t.Fatalf("calls %v", calls)
	}
}

func TestEnsureStartedKeepsOtherErrors(t *testing.T) {
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if err := c.EnsureStarted(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestCreateSessionRejectsBadName(t *testing.T) {
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("no request expected, got %s", r.URL)
	}).WithSession("a b")
	if err := c.CreateSession(context.Background()); err == nil {
		t.Fatal("want error")
	}
}

func TestRequestCode(t *testing.T) {
	c := fakeWAHA(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/negozio/auth/request-code" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["phoneNumber"] != "393331234567" {
			t.Errorf("phoneNumber %q", body["phoneNumber"])
		}
		_, _ = io.WriteString(w, `{"code":"ABCD-EFGH"}`)
	}).WithSession("negozio")
	code, err := c.RequestCode(context.Background(), "+39 333 123 4567")
	if err != nil || code != "ABCD-EFGH" {
		t.Fatalf("got %q, %v", code, err)
	}
}
