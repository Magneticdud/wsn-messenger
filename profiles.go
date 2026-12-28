package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

// I profili creati dall'app restano separati da config.json e dagli override d'ambiente.
type deviceProfile struct {
	config.Profile
	AllowLANHTTP bool   `json:"allowLanHttp,omitempty"`
	Session      string `json:"session"`
	KeyID        string `json:"keyId"`
}

func devicesPath() string { return filepath.Join(filepath.Dir(config.Path()), "devices.json") }

func (a *App) checkDevice(p deviceProfile) error {
	if !config.ValidProfileName(p.Name) || !waha.ValidSessionName(p.Session) {
		return errors.New("nome profilo o sessione non valido")
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return errors.New("URL WAHA non valido")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme == "http" && ip.IsPrivate() {
		if !p.AllowLANHTTP {
			return errors.New("per HTTP su IP privato devi accettare il rischio di una connessione non cifrata")
		}
		return nil
	}
	if p.AllowLANHTTP {
		return errors.New("il consenso HTTP è valido solo per un IP privato in LAN")
	}
	local := strings.EqualFold(u.Hostname(), "localhost") || ip.IsLoopback()
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return errors.New("usa HTTPS oppure indica un IP privato della LAN (IPv4 in quattro numeri decimali senza zeri iniziali)")
	}
	return nil
}

func readDevices() ([]deviceProfile, error) {
	data, err := os.ReadFile(devicesPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []deviceProfile
	if json.Unmarshal(data, &list) != nil {
		return nil, errors.New("devices.json non valido")
	}
	return list, nil
}

func (a *App) loadDevices() error {
	list, err := readDevices()
	if err != nil {
		return err
	}
	// Prima dello startup anche un dispositivo chiamato "waha" ha la precedenza.
	if len(list) > 0 && a.fallback != nil {
		a.profiles = nil
	}
	seen := map[string]bool{}
	a.conflicts = map[string]bool{}
	for _, p := range list {
		key := strings.ToLower(p.Name)
		if seen[key] {
			return errors.New("profilo duplicato in devices.json")
		}
		seen[key] = true
		if err := a.checkDevice(p); err != nil {
			return fmt.Errorf("devices.json: %w", err)
		}
		if p.KeyID == "" || p.APIKey == "" {
			return errors.New("credenziali mancanti in devices.json")
		}
		// Conserva anche le voci inattive nello snapshot per i salvataggi successivi.
		if a.hasProfile(p.Name) {
			a.conflicts[key] = true
			a.managed = append(a.managed, p)
			slog.Warn("profilo dispositivo sospeso: rinomina il profilo statico e riavvia WSN", "profilo", p.Name)
			continue
		}
		a.activate(p)
	}
	return nil
}

func (a *App) saveDevices(list []deviceProfile) error {
	path := devicesPath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Il mutex di App copre solo questa istanza. Evita che una seconda
	// istanza ripristini un profilo già rimosso o perda una nuova chiave.
	// Il sistema operativo rilascia il blocco anche in caso di crash.
	lock, err := os.OpenFile(path+".lck", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lockDevices(lock); err != nil {
		return fmt.Errorf("blocco devices.json: %w", err)
	}
	current, err := readDevices()
	if err != nil {
		return err
	}
	if !slices.Equal(current, a.managed) {
		return errors.New("profili modificati da un’altra istanza, riavvia WSN")
	}
	f, err := os.CreateTemp(dir, ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(list)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func (a *App) connect(s *server) {
	ctx, cancel := context.WithCancel(a.ctx)
	s.cancel = cancel
	go a.listen(ctx, s)
}

func (a *App) activate(p deviceProfile) {
	s := &server{name: p.Name, session: p.Session, base: waha.New(p.BaseURL, p.APIKey, "")}
	s.base.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if a.cfg.RecordDir != "" {
		s.rec = &recorder.Recorder{Dir: filepath.Join(a.cfg.RecordDir, p.Name)}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fallback != nil && len(a.profiles) == 1 && a.profiles[0] == a.fallback {
		if stop := a.fallback.cancel; stop != nil {
			stop()
		}
		a.profiles = nil
	}
	a.managed = append(a.managed, p)
	a.profiles = append(a.profiles, s)
	if a.running {
		a.connect(s)
	}
}

func (a *App) hasProfile(name string) bool {
	for _, existing := range a.Profiles() {
		if strings.EqualFold(name, existing) {
			return true
		}
	}
	return false
}

// AddDeviceProfile restituisce l'ID pubblico della chiave per la revoca.
func (a *App) AddDeviceProfile(name, baseURL, session, admin string, allowLANHTTP bool) (string, error) {
	a.edit.Lock()
	defer a.edit.Unlock()
	p := deviceProfile{Profile: config.Profile{Name: name, BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}, Session: session, AllowLANHTTP: allowLANHTTP}
	if err := a.checkDevice(p); err != nil {
		return "", err
	}
	if a.hasProfile(name) {
		return "", errors.New("profilo già presente")
	}
	if strings.TrimSpace(admin) == "" {
		return "", errors.New("chiave admin mancante")
	}
	ctx, cancel := a.call()
	defer cancel()
	var err error
	p.KeyID, p.APIKey, err = waha.New(p.BaseURL, admin, session).CreateSessionKey(ctx)
	if err != nil {
		slog.Warn("creazione chiave WAHA fallita", "err", err)
		if errors.Is(err, waha.ErrKeyNotSent) {
			return "", err
		}
	} else {
		err = a.saveDevices(append(a.managed, p))
	}
	if err != nil {
		if p.KeyID != "" {
			return "", fmt.Errorf("%w; revoca la chiave %s su WAHA", err, p.KeyID)
		}
		return "", fmt.Errorf("%w. WAHA potrebbe aver creato una chiave per la sessione %q. Controlla le chiavi attive nella dashboard e revoca solo quella indesiderata dopo averla identificata", err, session)
	}
	a.activate(p)
	return p.KeyID, nil
}

// RemoveDeviceProfile scollega il dispositivo localmente. La revoca richiede l'admin.
func (a *App) RemoveDeviceProfile(name string) (string, error) {
	a.edit.Lock()
	defer a.edit.Unlock()
	if a.conflicts[strings.ToLower(name)] {
		return "", errors.New("profilo dispositivo sospeso per conflitto con un profilo statico")
	}
	for i, p := range a.managed {
		if p.Name != name {
			continue
		}
		next := append([]deviceProfile{}, a.managed[:i]...)
		next = append(next, a.managed[i+1:]...)
		if err := a.saveDevices(next); err != nil {
			return "", err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		j := slices.IndexFunc(a.profiles, func(s *server) bool { return s.name == name && s.session != "" })
		if stop := a.profiles[j].cancel; stop != nil {
			stop()
		}
		a.profiles = slices.Delete(a.profiles, j, j+1)
		a.managed = next
		if len(a.profiles) == 0 && a.fallback != nil {
			a.profiles = append(a.profiles, a.fallback)
			if a.running {
				a.connect(a.fallback)
			}
		}
		return p.KeyID, nil
	}
	return "", errProfile
}

// DeviceInfo espone alla GUI solo i dati pubblici dei profili gestibili.
type DeviceInfo struct {
	Name      string `json:"name"`
	Session   string `json:"session"`
	KeyID     string `json:"keyId"`
	Suspended bool   `json:"suspended"`
}

func (a *App) DeviceProfiles() []DeviceInfo {
	a.edit.Lock()
	defer a.edit.Unlock()
	out := []DeviceInfo{}
	for _, p := range a.managed {
		out = append(out, DeviceInfo{Name: p.Name, Session: p.Session, KeyID: p.KeyID, Suspended: a.conflicts[strings.ToLower(p.Name)]})
	}
	return out
}
