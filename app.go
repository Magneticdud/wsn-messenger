package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

// App è il ponte tra il frontend (window.go.main.App.*) e WAHA.
// Ogni sessione WAHA è un account (un numero di telefono); i comandi vanno
// alla sessione scelta nel selettore, gli eventi arrivano da tutte.
type App struct {
	ctx  context.Context
	cfg  config.Config
	base *waha.Client // server e chiave; la sessione la mette cur()
	rec  *recorder.Recorder

	mu      sync.RWMutex
	session string
}

func NewApp(cfg config.Config) *App {
	a := &App{cfg: cfg, base: waha.New(cfg.BaseURL, cfg.APIKey, cfg.Session), session: cfg.Session}
	if cfg.RecordDir != "" {
		a.rec = &recorder.Recorder{Dir: cfg.RecordDir}
	}
	return a
}

// startup parte quando la finestra è pronta: apre il WebSocket degli eventi
// di tutte le sessioni e li inoltra al frontend come "waha:event"
// (nome, sessione, payload); il frontend tiene quelli dell'account scelto.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go func() {
		_ = a.base.WithSession("*").Listen(ctx, func(ev waha.Event) {
			if a.rec != nil {
				if _, err := a.rec.Save(ev); err != nil {
					slog.Error("record", "err", err)
				}
			}
			runtime.EventsEmit(ctx, "waha:event", ev.Event, ev.Session, ev.Payload)
		}, func(state string) {
			runtime.EventsEmit(ctx, "waha:ws", state)
		})
	}()
}

func (a *App) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, 30*time.Second)
}

// cur è il client della sessione scelta.
func (a *App) cur() *waha.Client {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.base.WithSession(a.session)
}

// Sessions elenca gli account (sessioni) del server, anche quelli fermi.
func (a *App) Sessions() ([]waha.SessionInfo, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.base.Sessions(ctx)
}

// Session è il nome della sessione scelta.
func (a *App) Session() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.session
}

// SelectSession passa a un altro account.
func (a *App) SelectSession(name string) error {
	if !waha.ValidSessionName(name) {
		return errors.New("nome di account non valido: lettere, cifre, - e _")
	}
	a.mu.Lock()
	a.session = name
	a.mu.Unlock()
	return nil
}

// CreateSession crea un nuovo account, lo avvia e lo sceglie: subito dopo
// la sessione chiede il QR o il codice di abbinamento.
func (a *App) CreateSession(name string) error {
	name = strings.TrimSpace(name)
	if !waha.ValidSessionName(name) {
		return errors.New("nome di account non valido: lettere, cifre, - e _")
	}
	ctx, cancel := a.call()
	defer cancel()
	if err := a.base.WithSession(name).CreateSession(ctx); err != nil {
		return err
	}
	return a.SelectSession(name)
}

// Status restituisce lo stato della sessione scelta.
func (a *App) Status() (*waha.SessionInfo, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().SessionInfo(ctx)
}

// StartSession avvia la sessione scelta, creandola se sul server non c'è.
func (a *App) StartSession() error {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().EnsureStarted(ctx)
}

// RequestCode chiede il codice da digitare sul telefono al posto del QR.
func (a *App) RequestCode(phone string) (string, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().RequestCode(ctx, phone)
}

// QR restituisce il QR di abbinamento come data URL.
func (a *App) QR() (string, error) {
	ctx, cancel := a.call()
	defer cancel()
	mime, data, err := a.cur().QR(ctx)
	if err != nil {
		return "", err
	}
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + data, nil
}

// Chats elenca le chat recenti.
func (a *App) Chats(limit int) ([]waha.ChatSummary, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().ChatsOverview(ctx, limit, 0)
}

// Messages restituisce gli ultimi messaggi di una chat, dal più vecchio.
func (a *App) Messages(chatID string, limit int) ([]waha.Message, error) {
	ctx, cancel := a.call()
	defer cancel()
	msgs, err := a.cur().Messages(ctx, chatID, limit)
	if err != nil {
		return nil, err
	}
	// WAHA li dà dal più recente; la conversazione si legge dall'alto in basso.
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// SendText manda un messaggio.
func (a *App) SendText(chatID, text string) (*waha.Message, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().SendText(ctx, chatID, strings.TrimRight(text, "\n"), "")
}

// MarkSeen segna la chat come letta.
func (a *App) MarkSeen(chatID string) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().SendSeen(ctx, chatID)
}

// Typing accende o spegne "sta scrivendo...".
func (a *App) Typing(chatID string, on bool) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().Typing(ctx, chatID, on)
}

// SetPresence imposta "online" o "offline".
func (a *App) SetPresence(presence string) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.cur().SetPresence(ctx, presence)
}

// Recording dice se gli eventi vengono salvati su file, e dove.
func (a *App) Recording() string {
	if a.rec == nil {
		return ""
	}
	return a.rec.Dir
}
