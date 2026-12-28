package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"wsn/internal/config"
	"wsn/internal/waha"
)

func isolateDevices(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, env := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "APPDATA"} {
		t.Setenv(env, dir)
	}
	if !strings.HasPrefix(devicesPath(), dir+string(filepath.Separator)) {
		t.Fatal("directory di test non isolata")
	}
}
func TestDeviceProfiles(t *testing.T) {
	isolateDevices(t)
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
	id, err := a.AddDeviceProfile("desk", srv.URL, "one", "admin-secret", false)
	if err != nil || id != "device1" {
		t.Fatal(id, err)
	}
	if _, err := a.AddDeviceProfile("DESK", srv.URL, "one", "admin-secret", false); err == nil {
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
		if got := app.DeviceProfiles(); len(got) != 1 || got[0] != (DeviceInfo{Name: "desk", Session: "one", KeyID: "device1"}) {
			t.Fatal(got)
		}
		if _, _, err := app.on("desk/two"); err == nil || !strings.Contains(err.Error(), "desk") || !strings.Contains(err.Error(), "two") {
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

	if _, err := stale.AddDeviceProfile("other", srv.URL, "one", "admin-secret", false); err == nil || !strings.Contains(err.Error(), "device1") || stale.server("other") != nil || len(newApp().managed) != 0 {
		t.Fatal("scrittura concorrente", err)
	}
}

func TestIssuanceRecovery(t *testing.T) {
	isolateDevices(t)
	for _, tc := range []struct{ body, want string }{
		{`{"id":"issued-id","key":"secret","actions":{"read":"true"}}`, "revoca la chiave issued-id"},
		{`{"key":"secret"`, "chiavi attive"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(tc.body)) }))
		a := NewApp(config.Config{})
		a.ctx = t.Context()
		id, err := a.AddDeviceProfile("desk", srv.URL, "shop", "admin", false)
		srv.Close()
		if err == nil || id != "" || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") || len(a.Profiles()) != 0 {
			t.Fatal("recupero", err)
		}
		if tc.want == "chiavi attive" && !strings.Contains(err.Error(), "shop") {
			t.Fatal("sessione assente")
		}
	}
}

func TestDeviceConflict(t *testing.T) {
	isolateDevices(t)
	a := NewApp(config.Config{Profiles: []config.Profile{{Name: "local"}, {Name: "desk", BaseURL: "https://static.example"}}, Session: "local/default"})
	p := deviceProfile{Profile: config.Profile{Name: "desk", BaseURL: "https://device.example", APIKey: "key"}, KeyID: "id", Session: "one"}
	other := p
	other.Name = "other"
	if err := a.saveDevices([]deviceProfile{p, other}); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveState(config.State{LastSession: "desk/one"}); err != nil {
		t.Fatal(err)
	}
	if err := a.loadDevices(); err != nil {
		t.Fatal(err)
	}
	if a.DefaultSession() != "local/default" || a.server("desk").base.BaseURL != "https://static.example" || a.server("other") == nil {
		t.Fatal("profilo errato")
	}
	if got := a.DeviceProfiles(); len(got) != 2 || !got[0].Suspended || got[0].KeyID != p.KeyID || got[1].Suspended {
		t.Fatalf("stato conflitti: %+v", got)
	}
	if _, err := a.RemoveDeviceProfile("desk"); err == nil {
		t.Fatal("rimosso profilo sospeso")
	}
	if _, err := a.RemoveDeviceProfile("other"); err != nil {
		t.Fatal(err)
	}
	list, err := readDevices()
	if err != nil || len(list) != 1 || list[0] != p {
		t.Fatal("perso profilo sospeso", err)
	}
}

func TestDeviceLock(t *testing.T) {
	isolateDevices(t)
	a := NewApp(config.Config{})
	if err := a.saveDevices(nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(devicesPath()+".lck", os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockDevices(f); err != nil {
		t.Fatal(err)
	}
	if err := a.saveDevices(nil); err == nil {
		t.Fatal("blocco ignorato")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.saveDevices(nil); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceKeySNI(t *testing.T) {
	isolateDevices(t)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("POST inatteso") }))
	srv.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) { return &tls.Config{}, nil }}
	srv.StartTLS()
	var captured bytes.Buffer
	old, writer, flags := slog.Default(), log.Writer(), log.Flags()
	defer func() {
		slog.SetDefault(old)
		log.SetOutput(writer)
		log.SetFlags(flags)
	}()
	slog.SetDefault(slog.New(slog.NewTextHandler(&captured, nil)))
	a := NewApp(config.Config{})
	a.ctx = t.Context()
	_, err := a.AddDeviceProfile("desk", srv.URL+"/secret-path", "one", "admin-secret", false)
	srv.Close()
	if !errors.Is(err, waha.ErrKeyNotSent) {
		t.Fatalf("atteso errore prima dell'invio, ottenuto %v", err)
	}
	for _, msg := range []string{err.Error(), captured.String()} {
		if !strings.Contains(msg, "SNI") || strings.Contains(msg, "secret") || strings.Contains(msg, "potrebbe") {
			t.Errorf("diagnostica inattesa: %s", msg)
		}
	}
}

func TestLANHTTPConsent(t *testing.T) {
	isolateDevices(t)
	a := NewApp(config.Config{})
	p := deviceProfile{Profile: config.Profile{Name: "desk", APIKey: "limited"}, Session: "one", KeyID: "id"}
	for _, host := range []string{"10.1.2.3", "172.16.0.1", "172.31.255.254", "[fd12::1]", "[::ffff:192.168.1.2]", "192.168.10.190"} {
		p.BaseURL = "http://" + host + ":3000"
		p.AllowLANHTTP = false
		if a.checkDevice(p) == nil {
			t.Fatalf("HTTP senza consenso: %s", host)
		}
		p.AllowLANHTTP = true
		if err := a.checkDevice(p); err != nil {
			t.Fatalf("%s: %v", host, err)
		}
	}
	if err := a.saveDevices([]deviceProfile{p}); err != nil {
		t.Fatal(err)
	}
	restored := NewApp(config.Config{})
	if err := restored.loadDevices(); err != nil || restored.server("desk") == nil || !restored.managed[0].AllowLANHTTP {
		t.Fatal("consenso perso al riavvio", err)
	}
	for _, host := range []string{"192.168.001.001", "192.168.1", "0xc0.0xa8.1.1", "172.32.0.1", "8.8.8.8", "169.254.169.254", "[2001:db8::1]", "192.168.0.1.example.org", "192.168.0.1@8.8.8.8", "waha.local"} {
		p.BaseURL = "http://" + host
		for _, consent := range []bool{false, true} {
			p.AllowLANHTTP = consent
			if a.checkDevice(p) == nil {
				t.Fatalf("HTTP fuori LAN: %s consenso=%t", host, consent)
			}
		}
	}
}

func TestImplicitLocalLifecycle(t *testing.T) {
	isolateDevices(t)
	for _, key := range []string{"WAHA_URL", "WAHA_API_KEY", "WAHA_SESSION", "WSN_RECORD_DIR"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	load := func() *App {
		t.Helper()
		cfg, err := config.Load()
		if err != nil {
			t.Fatal(err)
		}
		a := NewApp(cfg)
		if err := a.loadDevices(); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := load()
	if a.server("waha") == nil || a.DefaultSession() != "waha/default" {
		t.Fatal("manca il server di primo avvio")
	}
	stopped := false
	a.server("waha").cancel = func() { stopped = true }
	for _, name := range []string{"desk", "shop", "home"} {
		p := deviceProfile{Profile: config.Profile{Name: name, BaseURL: "https://example.org", APIKey: "test"}, Session: "one", KeyID: name}
		if err := a.saveDevices(append(a.managed, p)); err != nil {
			t.Fatal(err)
		}
		a.activate(p)
	}
	if !stopped || a.server("waha") != nil || a.DefaultSession() != "desk/one" {
		t.Fatal("localhost ancora attivo", a.Profiles())
	}
	if err := a.RememberSession("shop/one"); err != nil {
		t.Fatal(err)
	}
	a = load()
	if len(a.Profiles()) != 3 || a.server("waha") != nil || a.DefaultSession() != "shop/one" {
		t.Fatal("riavvio", a.Profiles(), a.DefaultSession())
	}
	t.Setenv("WAHA_URL", "http://localhost:3000")
	explicit := load()
	if len(explicit.Profiles()) != 4 || explicit.server("waha") == nil {
		t.Fatal("localhost esplicito rimosso")
	}
	for _, name := range a.Profiles() {
		if _, err := a.RemoveDeviceProfile(name); err != nil {
			t.Fatal(err)
		}
	}
	if a.server("waha") == nil || a.DefaultSession() != "waha/default" {
		t.Fatal("localhost non ripristinato")
	}
}
