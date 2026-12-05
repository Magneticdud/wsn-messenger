package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// State è quello che wsn ricorda da solo tra un avvio e l'altro. Sta in un
// file a parte (state.json) perché config.json è dell'utente: wsn non lo
// riscrive mai.
type State struct {
	LastSession string `json:"lastSession"` // ultimo account scelto nel selettore
}

// StatePath è il percorso di state.json, accanto a config.json.
func StatePath() string { return filepath.Join(filepath.Dir(Path()), "state.json") }

// LoadState legge state.json; se manca o è rovinato restituisce lo stato vuoto:
// è solo una comodità, non deve mai impedire l'avvio.
func LoadState() State {
	var s State
	if data, err := os.ReadFile(StatePath()); err == nil {
		_ = json.Unmarshal(data, &s)
	}
	return s
}

// SaveState scrive state.json passando da un file temporaneo, così un
// arresto a metà non lascia un file troncato.
func SaveState(s State) error {
	p := StatePath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
