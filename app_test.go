package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"wsn/internal/config"
)

// Ogni profilo si elenca da solo, con gli identificativi "profilo/sessione":
// un server giù dà errore solo per il suo profilo.
func TestProfileSessions(t *testing.T) {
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

	list, err := a.ProfileSessions("casa")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != "casa/default" || list[1].ID != "casa/negozio" {
		t.Fatalf("accounts: %+v", list)
	}
	if list[0].Profile != "casa" || list[0].Name != "default" {
		t.Fatalf("account: %+v", list[0])
	}
	if _, err := a.ProfileSessions("lavoro"); err == nil {
		t.Fatal("errore atteso dal server giù")
	}
	if _, err := a.ProfileSessions("altro"); err != errProfile {
		t.Fatalf("profilo sconosciuto: %v", err)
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

func TestChatsPhoneChange(t *testing.T) {
	phone := "old"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/sessions/default":
			w.Write([]byte(`{"me":{"id":"` + phone + `"}}`))
		case "/api/default/chats/overview":
			w.Write([]byte(`[{"id":"111@c.us","name":"overview"}]`))
		case "/api/contacts/all":
			if phone == "old" {
				w.Write([]byte(`[{"id":"111@c.us","name":"private old name"}]`))
			} else {
				http.Error(w, "unavailable", 500)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := NewApp(config.Config{Profiles: []config.Profile{{Name: "test", BaseURL: server.URL}}})
	a.ctx = context.Background()
	old, err := a.Chats("test/default", 10)
	if err != nil || len(old) != 1 || old[0].Name != "private old name" {
		t.Fatalf("initial: %+v %v", old, err)
	}
	phone = "new"
	fresh, err := a.Chats("test/default", 10)
	if err != nil || len(fresh) != 1 || fresh[0].Name != "overview" {
		t.Fatalf("new phone: %+v %v", fresh, err)
	}
}
