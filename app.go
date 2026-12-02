package main

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

// App è il ponte tra il frontend (window.go.main.App.*) e WAHA.
type App struct {
	ctx context.Context
	cfg config.Config
	wa  *waha.Client
	rec *recorder.Recorder
}

func NewApp(cfg config.Config) *App {
	a := &App{cfg: cfg, wa: waha.New(cfg.BaseURL, cfg.APIKey, cfg.Session)}
	if cfg.RecordDir != "" {
		a.rec = &recorder.Recorder{Dir: cfg.RecordDir}
	}
	return a
}

// startup parte quando la finestra è pronta: apre il WebSocket degli eventi
// e li inoltra al frontend come "waha:event".
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go func() {
		_ = a.wa.Listen(ctx, func(ev waha.Event) {
			if a.rec != nil {
				if _, err := a.rec.Save(ev); err != nil {
					slog.Error("record", "err", err)
				}
			}
			runtime.EventsEmit(ctx, "waha:event", ev.Event, ev.Payload)
		}, func(state string) {
			runtime.EventsEmit(ctx, "waha:ws", state)
		})
	}()
}

func (a *App) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, 30*time.Second)
}

// Status restituisce lo stato della sessione WAHA.
func (a *App) Status() (*waha.SessionInfo, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.wa.SessionInfo(ctx)
}

// StartSession avvia la sessione se è ferma.
func (a *App) StartSession() error {
	ctx, cancel := a.call()
	defer cancel()
	return a.wa.StartSession(ctx)
}

// QR restituisce il QR di abbinamento come data URL.
func (a *App) QR() (string, error) {
	ctx, cancel := a.call()
	defer cancel()
	mime, data, err := a.wa.QR(ctx)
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
	return a.wa.ChatsOverview(ctx, limit, 0)
}

// Messages restituisce gli ultimi messaggi di una chat, dal più vecchio.
func (a *App) Messages(chatID string, limit int) ([]waha.Message, error) {
	ctx, cancel := a.call()
	defer cancel()
	msgs, err := a.wa.Messages(ctx, chatID, limit)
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
	return a.wa.SendText(ctx, chatID, strings.TrimRight(text, "\n"), "")
}

// MarkSeen segna la chat come letta.
func (a *App) MarkSeen(chatID string) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.wa.SendSeen(ctx, chatID)
}

// Typing accende o spegne "sta scrivendo...".
func (a *App) Typing(chatID string, on bool) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.wa.Typing(ctx, chatID, on)
}

// SetPresence imposta "online" o "offline".
func (a *App) SetPresence(presence string) error {
	ctx, cancel := a.call()
	defer cancel()
	return a.wa.SetPresence(ctx, presence)
}

// Recording dice se gli eventi vengono salvati su file, e dove.
func (a *App) Recording() string {
	if a.rec == nil {
		return ""
	}
	return a.rec.Dir
}
