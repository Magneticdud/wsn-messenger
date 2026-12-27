package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Session string `json:"session"`
	KeyID   string `json:"keyId"`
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
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(local && u.Scheme == "http") {
		return errors.New("usa HTTPS per WAHA remoto")
	}
	for _, name := range a.Profiles() {
		if strings.EqualFold(name, p.Name) {
			return errors.New("profilo già presente")
		}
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
	for _, p := range list {
		if err := a.checkDevice(p); err != nil {
			return fmt.Errorf("devices.json: %w", err)
		}
		if p.KeyID == "" || p.APIKey == "" {
			return errors.New("credenziali mancanti in devices.json")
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
	lock := path + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("blocco devices.json: %w", err)
	}
	defer os.Remove(lock)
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
	a.managed = append(a.managed, p)
	a.profiles = append(a.profiles, s)
	if a.running {
		a.connect(s)
	}
}

// AddDeviceProfile restituisce l'ID pubblico della chiave per la revoca.
func (a *App) AddDeviceProfile(name, baseURL, session, admin string) (string, error) {
	a.edit.Lock()
	defer a.edit.Unlock()
	p := deviceProfile{Profile: config.Profile{Name: name, BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}, Session: session}
	if err := a.checkDevice(p); err != nil {
		return "", err
	}
	ctx, cancel := a.call()
	defer cancel()
	var err error
	p.KeyID, p.APIKey, err = waha.New(p.BaseURL, admin, session).CreateSessionKey(ctx)
	if err == nil {
		err = a.saveDevices(append(a.managed, p))
	}
	if err != nil {
		if p.KeyID != "" {
			return "", fmt.Errorf("%w; revoca la chiave %s su WAHA", err, p.KeyID)
		}
		return "", err
	}
	a.activate(p)
	return p.KeyID, nil
}

// RemoveDeviceProfile scollega il dispositivo localmente. La revoca richiede l'admin.
func (a *App) RemoveDeviceProfile(name string) (string, error) {
	a.edit.Lock()
	defer a.edit.Unlock()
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
		j := len(a.cfg.Profiles) + i
		if stop := a.profiles[j].cancel; stop != nil {
			stop()
		}
		a.profiles = slices.Delete(a.profiles, j, j+1)
		a.managed = next
		return p.KeyID, nil
	}
	return "", errProfile
}
