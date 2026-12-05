package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

// App è il ponte tra il frontend (window.go.main.App.*) e WAHA.
// Ogni sessione WAHA è un account (un numero di telefono). L'account scelto
// lo tiene solo il frontend e lo passa a ogni chiamata: così una risposta
// in volo durante un cambio di account non può finire sull'account sbagliato.
// Gli eventi arrivano da tutte le sessioni.
type App struct {
	ctx  context.Context
	cfg  config.Config
	base *waha.Client // server e chiave; la sessione la mette on()
	rec  *recorder.Recorder
	lids waha.LIDResolver // LID → numero, per non mostrare i LID come telefoni
}

func NewApp(cfg config.Config) *App {
	a := &App{cfg: cfg, base: waha.New(cfg.BaseURL, cfg.APIKey, cfg.Session)}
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
			// Il registratore ha già salvato l'evento originale; al frontend
			// arriva con i LID tradotti in numeri, come le chat in lista.
			payload := ev.Payload
			if waha.ValidSessionName(ev.Session) {
				lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				payload = a.lids.PhonePayload(lctx, a.base.WithSession(ev.Session), ev.Event, payload)
				cancel()
			}
			runtime.EventsEmit(ctx, "waha:event", ev.Event, ev.Session, payload)
		}, func(state string) {
			runtime.EventsEmit(ctx, "waha:ws", state)
		})
	}()
}

func (a *App) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, 30*time.Second)
}

var errSessionName = errors.New("nome di account non valido: lettere, cifre, - e _")

// on è il client per l'account session.
func (a *App) on(session string) (*waha.Client, error) {
	if !waha.ValidSessionName(session) {
		return nil, errSessionName
	}
	return a.base.WithSession(session), nil
}

// Sessions elenca gli account (sessioni) del server, anche quelli fermi.
func (a *App) Sessions() ([]waha.SessionInfo, error) {
	ctx, cancel := a.call()
	defer cancel()
	return a.base.Sessions(ctx)
}

// DefaultSession è l'account da aprire all'avvio: WAHA_SESSION se è
// impostata, altrimenti l'ultimo scelto nel selettore, altrimenti il config.
func (a *App) DefaultSession() string {
	if !a.cfg.SessionFromEnv {
		if last := config.LoadState().LastSession; waha.ValidSessionName(last) {
			return last
		}
	}
	return a.cfg.Session
}

// RememberSession salva l'account scelto, per riaprirlo al prossimo avvio.
func (a *App) RememberSession(name string) error {
	if !waha.ValidSessionName(name) {
		return errSessionName
	}
	st := config.LoadState()
	if st.LastSession == name {
		return nil
	}
	st.LastSession = name
	return config.SaveState(st)
}

// CreateSession crea un nuovo account e lo avvia: subito dopo la sessione
// chiede il QR o il codice di abbinamento.
func (a *App) CreateSession(name string) error {
	c, err := a.on(strings.TrimSpace(name))
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.CreateSession(ctx)
}

// Status restituisce lo stato della sessione scelta.
func (a *App) Status(session string) (*waha.SessionInfo, error) {
	c, err := a.on(session)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SessionInfo(ctx)
}

// StartSession avvia la sessione scelta, creandola se sul server non c'è.
func (a *App) StartSession(session string) error {
	c, err := a.on(session)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.EnsureStarted(ctx)
}

// RequestCode chiede il codice da digitare sul telefono al posto del QR.
func (a *App) RequestCode(session, phone string) (string, error) {
	c, err := a.on(session)
	if err != nil {
		return "", err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.RequestCode(ctx, phone)
}

// QR restituisce il QR di abbinamento come data URL.
func (a *App) QR(session string) (string, error) {
	c, err := a.on(session)
	if err != nil {
		return "", err
	}
	ctx, cancel := a.call()
	defer cancel()
	mime, data, err := c.QR(ctx)
	if err != nil {
		return "", err
	}
	if mime == "" {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + data, nil
}

// Chats elenca le chat recenti.
func (a *App) Chats(session string, limit int) ([]waha.ChatSummary, error) {
	c, err := a.on(session)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.ChatsOverview(ctx, limit, 0)
}

// Messages restituisce gli ultimi messaggi di una chat, dal più vecchio.
func (a *App) Messages(session, chatID string, limit int) ([]waha.Message, error) {
	c, err := a.on(session)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	msgs, err := c.Messages(ctx, chatID, limit)
	if err != nil {
		return nil, err
	}
	a.lids.PhoneMessages(ctx, c, msgs)
	// WAHA li dà dal più recente; la conversazione si legge dall'alto in basso.
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// SendText manda un messaggio.
func (a *App) SendText(session, chatID, text string) (*waha.Message, error) {
	c, err := a.on(session)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SendText(ctx, chatID, strings.TrimRight(text, "\n"), "")
}

// MarkSeen segna la chat come letta.
func (a *App) MarkSeen(session, chatID string) error {
	c, err := a.on(session)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SendSeen(ctx, chatID)
}

// Typing accende o spegne "sta scrivendo...".
func (a *App) Typing(session, chatID string, on bool) error {
	c, err := a.on(session)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.Typing(ctx, chatID, on)
}

// SetPresence imposta "online" o "offline".
func (a *App) SetPresence(session, presence string) error {
	c, err := a.on(session)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SetPresence(ctx, presence)
}

// Recording dice se gli eventi vengono salvati su file, e dove.
func (a *App) Recording() string {
	if a.rec == nil {
		return ""
	}
	return a.rec.Dir
}
