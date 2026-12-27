package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wsn/internal/config"
)

func TestDeviceProfiles(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "APPDATA"} {
		t.Setenv(env, dir)
	}
	if !strings.HasPrefix(devicesPath(), dir+string(filepath.Separator)) {
		t.Fatal("directory di test non isolata")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/keys":
			if r.Header.Get("X-Api-Key") != "admin-secret" {
				t.Error("admin assente")
			}
			w.Write([]byte(`{"id":"device1","key":"limited","isAdmin":false,"isActive":true,"session":"one","actions":{"read":true,"control":true,"send":true,"app":false,"delete":false,"setting":false}}`))
		case "/api/sessions":
			if r.Header.Get("X-Api-Key") != "limited" {
				t.Error("chiave non limitata")
			}
			w.Write([]byte(`[{"name":"one"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	newApp := func() *App {
		a := NewApp(config.Config{Profiles: []config.Profile{{Name: "local", APIKey: "static-secret"}}})
		a.ctx = t.Context()
		if err := a.loadDevices(); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := newApp()
	for _, url := range []string{"http://example.org", "https://user:pass@example.org", "https://example.org?token=a"} {
		if err := a.checkDevice(deviceProfile{Profile: config.Profile{Name: "desk", BaseURL: url}, Session: "one"}); err == nil {
			t.Fatal("URL accettato", url)
		}
	}
	id, err := a.AddDeviceProfile("desk", srv.URL, "one", "admin-secret")
	if err != nil || id != "device1" {
		t.Fatal(id, err)
	}
	if _, err := a.AddDeviceProfile("DESK", srv.URL, "one", "admin-secret"); err == nil {
		t.Fatal("duplicato")
	}
	if _, err := a.RemoveDeviceProfile("local"); err == nil {
		t.Fatal("profilo statico rimosso")
	}
	data, err := os.ReadFile(devicesPath())
	if err != nil || strings.Contains(string(data), "secret") {
		t.Fatal("salvataggio non sicuro", err)
	}
	if info, err := os.Stat(devicesPath()); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("permessi", err)
	}
	for _, app := range []*App{a, newApp()} {
		if _, _, err := app.on("desk/two"); err == nil {
			t.Fatal("altra sessione")
		}
		if list, err := app.ProfileSessions("desk"); err != nil || len(list) != 1 || list[0].ID != "desk/one" {
			t.Fatal("profilo non disponibile", err)
		}
	}
	stale := newApp()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	a.server("desk").cancel = stop
	if id, err := a.RemoveDeviceProfile("desk"); err != nil || id != "device1" || ctx.Err() == nil || a.server("desk") != nil || newApp().server("desk") != nil {
		t.Fatal("rimozione", err)
	}

	if _, err := stale.AddDeviceProfile("other", srv.URL, "one", "admin-secret"); err == nil || !strings.Contains(err.Error(), "device1") || stale.server("other") != nil || len(newApp().managed) != 0 {
		t.Fatal("scrittura concorrente", err)
	}
}
