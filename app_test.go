package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"wsn/internal/config"
)

// Un server giù su due: Sessions restituisce gli account dell'altro, con gli
// identificativi "profilo/sessione", e dice quale non ha risposto.
func TestSessionsWithOneServerDown(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"name":"default","status":"WORKING"},{"name":"negozio","status":"STOPPED"}]`))
	}))
	defer up.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close() // porta chiusa

	a := NewApp(config.Config{Profiles: []config.Profile{
		{Name: "casa", BaseURL: up.URL},
		{Name: "lavoro", BaseURL: downURL},
	}})
	a.ctx = context.Background()

	list, err := a.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Accounts) != 2 || list.Accounts[0].ID != "casa/default" || list.Accounts[1].ID != "casa/negozio" {
		t.Fatalf("accounts: %+v", list.Accounts)
	}
	if list.Accounts[0].Profile != "casa" || list.Accounts[0].Name != "default" {
		t.Fatalf("account: %+v", list.Accounts[0])
	}
	if _, ok := list.Down["lavoro"]; !ok || len(list.Down) != 1 {
		t.Fatalf("down: %+v", list.Down)
	}
}

func TestSessionsAllDown(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()

	a := NewApp(config.Config{Profiles: []config.Profile{{Name: "waha", BaseURL: downURL}}})
	a.ctx = context.Background()
	if _, err := a.Sessions(); err == nil {
		t.Fatal("errore atteso se nessun server risponde")
	}
}

func TestOnAccount(t *testing.T) {
	a := NewApp(config.Config{Profiles: []config.Profile{
		{Name: "casa", BaseURL: "http://a"},
		{Name: "lavoro", BaseURL: "http://b"},
	}})
	srv, c, err := a.on("lavoro/ufficio")
	if err != nil || srv.name != "lavoro" || c.Session != "ufficio" || c.BaseURL != "http://b" {
		t.Fatalf("on: %v %+v %v", srv, c, err)
	}
	// Senza profilo (state.json di una versione a un solo server): il primo.
	if srv, c, err := a.on("vecchio"); err != nil || srv.name != "casa" || c.Session != "vecchio" {
		t.Fatalf("senza profilo: %v %+v %v", srv, c, err)
	}
	for _, bad := range []string{"altro/x", "casa/", "casa/a b", "casa/x/y"} {
		if _, _, err := a.on(bad); err == nil {
			t.Errorf("on(%q): errore atteso", bad)
		}
	}
}

// Con più profili ognuno registra nella sua sottocartella; con uno solo la
// cartella resta quella di prima.
func TestRecordDirPerProfile(t *testing.T) {
	one := NewApp(config.Config{RecordDir: "/r", Profiles: []config.Profile{{Name: "waha", BaseURL: "http://a"}}})
	if got := one.profiles[0].rec.Dir; got != "/r" {
		t.Fatalf("un profilo: %s", got)
	}
	two := NewApp(config.Config{RecordDir: "/r", Profiles: []config.Profile{
		{Name: "casa", BaseURL: "http://a"},
		{Name: "lavoro", BaseURL: "http://b"},
	}})
	if got := two.profiles[1].rec.Dir; got != filepath.Join("/r", "lavoro") {
		t.Fatalf("due profili: %s", got)
	}
	if none := NewApp(config.Config{Profiles: []config.Profile{{Name: "waha", BaseURL: "http://a"}}}); none.profiles[0].rec != nil {
		t.Fatal("senza recordDir non si registra")
	}
}
