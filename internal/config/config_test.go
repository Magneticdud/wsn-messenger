package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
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
