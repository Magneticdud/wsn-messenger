package config

import (
	"os"
	"path/filepath"
	"testing"
)

// isolateConfigDir fa puntare os.UserConfigDir a una cartella temporanea su
// ogni sistema: XDG_CONFIG_HOME (Linux), HOME (macOS), APPDATA (Windows).
func isolateConfigDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
}

func TestStateRoundTrip(t *testing.T) {
	isolateConfigDir(t)
	if got := LoadState(); got.LastSession != "" {
		t.Fatalf("empty state expected, got %+v", got)
	}
	if err := SaveState(State{LastSession: "Federico"}); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(); got.LastSession != "Federico" {
		t.Fatalf("got %+v", got)
	}
	if filepath.Dir(StatePath()) != filepath.Dir(Path()) {
		t.Fatalf("state.json should sit next to config.json")
	}
}

func TestLoadStateIgnoresGarbage(t *testing.T) {
	isolateConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(StatePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(StatePath(), []byte("{rotto"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(); got.LastSession != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestSessionFromEnv(t *testing.T) {
	isolateConfigDir(t)
	c, err := Load()
	if err != nil || c.SessionFromEnv {
		t.Fatalf("without env: %+v, %v", c, err)
	}
	t.Setenv("WAHA_SESSION", "casa")
	c, err = Load()
	if err != nil || !c.SessionFromEnv || c.Session != "casa" {
		t.Fatalf("with env: %+v, %v", c, err)
	}
}

func writeConfig(t *testing.T, body string) {
	t.Helper()
	isolateConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(Path()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyConfigBecomesOneProfile(t *testing.T) {
	writeConfig(t, `{"baseUrl":"http://nas:3000","apiKey":"k","session":"negozio"}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Profiles) != 1 || c.Profiles[0] != (Profile{Name: LegacyProfile, BaseURL: "http://nas:3000", APIKey: "k"}) {
		t.Fatalf("profiles: %+v", c.Profiles)
	}
	if p, s := c.SplitAccount(c.Session); p != LegacyProfile || s != "negozio" {
		t.Fatalf("split: %s %s", p, s)
	}
}

func TestEmptyConfigDefaults(t *testing.T) {
	isolateConfigDir(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Profiles[0].BaseURL != "http://localhost:3000" || c.Session != "default" {
		t.Fatalf("%+v", c)
	}
}

func TestProfiles(t *testing.T) {
	writeConfig(t, `{"session":"lavoro/ufficio","profiles":[
		{"name":"casa","baseUrl":"http://127.0.0.1:3001","apiKey":"a"},
		{"name":"lavoro","baseUrl":" https://waha.ditta.it ","apiKey":"b"}]}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if p := c.Profile("lavoro"); p == nil || p.BaseURL != "https://waha.ditta.it" || p.APIKey != "b" {
		t.Fatalf("lavoro: %+v", p)
	}
	if c.Profile("altro") != nil {
		t.Fatal("profilo inesistente trovato")
	}
	if p, s := c.SplitAccount(c.Session); p != "lavoro" || s != "ufficio" {
		t.Fatalf("split: %s %s", p, s)
	}
	if p, s := c.SplitAccount("vecchio"); p != "casa" || s != "vecchio" {
		t.Fatalf("senza profilo va sul primo: %s %s", p, s)
	}
}

func TestProfilesRejectAmbiguousOrBadConfig(t *testing.T) {
	cases := map[string]string{
		"chiave in cima":  `{"apiKey":"x","profiles":[{"name":"a","baseUrl":"http://a"}]}`,
		"url in cima":     `{"baseUrl":"http://x","profiles":[{"name":"a","baseUrl":"http://a"}]}`,
		"nome con barra":  `{"profiles":[{"name":"a/b","baseUrl":"http://a"}]}`,
		"nome vuoto":      `{"profiles":[{"name":"","baseUrl":"http://a"}]}`,
		"nome ripetuto":   `{"profiles":[{"name":"a","baseUrl":"http://a"},{"name":"a","baseUrl":"http://b"}]}`,
		"solo maiuscole":  `{"profiles":[{"name":"casa","baseUrl":"http://a"},{"name":"Casa","baseUrl":"http://b"}]}`,
		"senza indirizzo": `{"profiles":[{"name":"a"}]}`,
		"profilo ignoto":  `{"session":"altro/x","profiles":[{"name":"a","baseUrl":"http://a"}]}`,
		"ignoto legacy":   `{"session":"lavoro/x"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			writeConfig(t, body)
			if _, err := Load(); err == nil {
				t.Fatal("errore atteso")
			}
		})
	}
	t.Run("WAHA_API_KEY con i profili", func(t *testing.T) {
		writeConfig(t, `{"profiles":[{"name":"a","baseUrl":"http://a"}]}`)
		t.Setenv("WAHA_API_KEY", "x")
		if _, err := Load(); err == nil {
			t.Fatal("errore atteso")
		}
	})
}
