// Package config legge la configurazione di wsn: file JSON in
// $XDG_CONFIG_HOME/wsn/config.json, sovrascrivibile con variabili d'ambiente.
package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type Config struct {
	BaseURL   string `json:"baseUrl"`   // WAHA_URL
	APIKey    string `json:"apiKey"`    // WAHA_API_KEY
	Session   string `json:"session"`   // WAHA_SESSION
	RecordDir string `json:"recordDir"` // WSN_RECORD_DIR; vuoto = non registrare

	// SessionFromEnv dice che Session viene da WAHA_SESSION: una scelta
	// esplicita per questo avvio, che vince sull'ultimo account ricordato.
	SessionFromEnv bool `json:"-"`
}

// Path è il percorso del file di configurazione.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "wsn", "config.json")
}

// Load legge il file (se c'è) e poi applica le variabili d'ambiente.
func Load() (Config, error) {
	c := Config{BaseURL: "http://localhost:3000", Session: "default"}
	data, err := os.ReadFile(Path())
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &c); err != nil {
			return c, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return c, err
	}
	for env, dst := range map[string]*string{
		"WAHA_URL":       &c.BaseURL,
		"WAHA_API_KEY":   &c.APIKey,
		"WAHA_SESSION":   &c.Session,
		"WSN_RECORD_DIR": &c.RecordDir,
	} {
		if v, ok := os.LookupEnv(env); ok {
			*dst = v
		}
	}
	_, c.SessionFromEnv = os.LookupEnv("WAHA_SESSION")
	return c, nil
}
