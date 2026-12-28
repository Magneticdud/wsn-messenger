// Package config legge la configurazione di wsn: file JSON in
// $XDG_CONFIG_HOME/wsn/config.json, sovrascrivibile con variabili d'ambiente.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Profile è un server WAHA con la sua chiave. Server diversi tengono
// separati gli account: chi ha la chiave di un server non vede gli altri.
type Profile struct {
	Name    string `json:"name"`    // breve, lettere, cifre, - e _; compare nel menu
	BaseURL string `json:"baseUrl"` // es. http://localhost:3000
	APIKey  string `json:"apiKey"`  // chiave del server o chiave limitata a una sessione
}

type Config struct {
	// Con un solo server bastano questi tre campi; con più server si usa Profiles.
	BaseURL string `json:"baseUrl"` // WAHA_URL
	APIKey  string `json:"apiKey"`  // WAHA_API_KEY

	Profiles []Profile `json:"profiles"`

	// Session è l'account da aprire al primo avvio: "profilo/sessione",
	// oppure solo "sessione" sul primo profilo.
	Session   string `json:"session"`   // WAHA_SESSION
	RecordDir string `json:"recordDir"` // WSN_RECORD_DIR; vuoto = non registrare

	// SessionFromEnv dice che Session viene da WAHA_SESSION: una scelta
	// esplicita per questo avvio, che vince sull'ultimo account ricordato.
	SessionFromEnv bool `json:"-"`

	// ImplicitLocal distingue il server di primo avvio da localhost configurato esplicitamente.
	ImplicitLocal bool `json:"-"`
}

// LegacyProfile è il nome del profilo implicito della configurazione a un solo server.
const LegacyProfile = "waha"

var profileName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func ValidProfileName(name string) bool { return profileName.MatchString(name) }

// Path è il percorso del file di configurazione.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "wsn", "config.json")
}

// Load legge il file (se c'è), applica le variabili d'ambiente e controlla
// i profili. Senza "profiles" ne crea uno solo da baseUrl e apiKey.
func Load() (Config, error) {
	var c Config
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
	c.ImplicitLocal = len(c.Profiles) == 0 && c.BaseURL == "" && c.APIKey == "" && c.Session == ""
	if c.Session == "" {
		c.Session = "default"
	}
	return c, c.normalize()
}

func (c *Config) normalize() error {
	if len(c.Profiles) == 0 {
		if c.BaseURL == "" {
			c.BaseURL = "http://localhost:3000"
		}
		c.Profiles = []Profile{{Name: LegacyProfile, BaseURL: c.BaseURL, APIKey: c.APIKey}}
		return c.checkSession()
	}
	// Con i profili, una chiave anche in cima sarebbe ambigua (a quale server
	// va?) e resterebbe in chiaro senza servire: meglio fermarsi.
	if c.BaseURL != "" || c.APIKey != "" {
		return errors.New(`con "profiles", baseUrl e apiKey vanno dentro ogni profilo (anche WAHA_URL e WAHA_API_KEY non valgono)`)
	}
	seen := map[string]bool{}
	for i := range c.Profiles {
		p := &c.Profiles[i]
		if !ValidProfileName(p.Name) {
			return fmt.Errorf("profilo %d: nome %q non valido (lettere, cifre, - e _, al massimo 32)", i+1, p.Name)
		}
		// Il nome è anche la sottocartella delle registrazioni: su un disco
		// che non distingue maiuscole "Casa" e "casa" finirebbero insieme.
		key := strings.ToLower(p.Name)
		if seen[key] {
			return fmt.Errorf("profilo %q ripetuto (le maiuscole non contano)", p.Name)
		}
		seen[key] = true
		p.BaseURL = strings.TrimSpace(p.BaseURL)
		if p.BaseURL == "" {
			return fmt.Errorf("profilo %q: manca baseUrl", p.Name)
		}
	}
	return c.checkSession()
}

// checkSession controlla che l'account di "session" (o WAHA_SESSION) sia su
// un profilo che esiste: un errore di battitura non deve aprire in silenzio
// un account di un altro server.
func (c *Config) checkSession() error {
	if p, _ := c.SplitAccount(c.Session); c.Profile(p) == nil {
		return fmt.Errorf("session %q: profilo %q sconosciuto", c.Session, p)
	}
	return nil
}

// Profile restituisce il profilo name; nil se non c'è.
func (c *Config) Profile(name string) *Profile {
	for i := range c.Profiles {
		if c.Profiles[i].Name == name {
			return &c.Profiles[i]
		}
	}
	return nil
}

// Un account è una sessione su un profilo: il suo identificativo è
// "profilo/sessione". I nomi non possono contenere "/", quindi è univoco.

// AccountID unisce profilo e sessione.
func AccountID(profile, session string) string { return profile + "/" + session }

// SplitAccount separa un identificativo di account. Senza "/" (stato salvato
// da versioni con un solo server) il profilo è il primo della configurazione.
func (c *Config) SplitAccount(id string) (profile, session string) {
	if p, s, ok := strings.Cut(id, "/"); ok {
		return p, s
	}
	return c.Profiles[0].Name, id
}
