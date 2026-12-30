package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

// App è il ponte tra il frontend (window.go.main.App.*) e WAHA.
// Un profilo è un server WAHA con la sua chiave; un account è una sessione
// su un profilo, identificata da "profilo/sessione". L'account scelto lo
// tiene solo il frontend e lo passa a ogni chiamata: così una risposta in
// volo durante un cambio di account non può finire sull'account sbagliato.
// Gli eventi arrivano da tutte le sessioni di tutti i profili.
type App struct {
	mu        sync.RWMutex
	edit      sync.Mutex
	managed   []deviceProfile
	conflicts map[string]bool
	running   bool
	ctx       context.Context
	cfg       config.Config
	profiles  []*server
	fallback  *server
}

// server è un profilo collegato: client senza sessione (la mette on()) e
// cache dei LID. Ogni server ha la sua cache: i dati non passano da uno all'altro.
type server struct {
	cancel  context.CancelFunc
	session string
	name    string
	base    *waha.Client
	lids    waha.LIDResolver   // LID → numero, per non mostrare i LID come telefoni
	book    waha.ContactBook   // rubrica dei contatti, per i nomi in lista
	rec     *recorder.Recorder // nil se non si registra
}

func NewApp(cfg config.Config) *App {
	a := &App{cfg: cfg}
	for _, p := range cfg.Profiles {
		srv := &server{name: p.Name, base: waha.New(p.BaseURL, p.APIKey, "")}
		if cfg.RecordDir != "" {
			srv.rec = &recorder.Recorder{Dir: recordDir(cfg, p.Name)}
		}
		a.profiles = append(a.profiles, srv)
	}
	if cfg.ImplicitLocal {
		a.fallback = a.profiles[0]
	}
	return a
}

// recordDir è la cartella delle registrazioni di un profilo. Con un solo
// profilo è recordDir com'era; con più profili ognuno ha la sua
// sottocartella, così i payload di server diversi non si mescolano.
func recordDir(cfg config.Config, profile string) string {
	if len(cfg.Profiles) < 2 {
		return cfg.RecordDir
	}
	return filepath.Join(cfg.RecordDir, profile)
}

func (a *App) server(name string) *server {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, s := range a.profiles {
		if s.name == name {
			return s
		}
	}
	return nil
}

// startup parte quando la finestra è pronta: per ogni profilo apre il
// WebSocket degli eventi di tutte le sessioni e li inoltra al frontend come
// "waha:event" (nome, account, payload); il frontend tiene quelli
// dell'account scelto. Lo stato del WebSocket arriva come "waha:ws" (stato, profilo).
// Con una chiave limitata a una sessione, WAHA restringe "*" a quella sessione.
func (a *App) startup(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ctx = ctx
	a.running = true
	for _, srv := range a.profiles {
		a.connect(srv)
	}
}

// La rimozione prende il lock in scrittura prima di annullare il listener.
func (a *App) emit(ctx context.Context, event string, args ...any) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if ctx.Err() == nil {
		runtime.EventsEmit(ctx, event, args...)
	}
}

func (a *App) listen(ctx context.Context, srv *server) {
	_ = srv.base.WithSession("*").Listen(ctx, func(ev waha.Event) {
		// I profili dispositivo scartano eventi estranei prima della registrazione.
		// Per i profili statici conserviamo anche i payload inattesi.
		if ctx.Err() != nil || (srv.session != "" && ev.Session != srv.session) {
			return
		}
		if srv.rec != nil {
			if _, err := srv.rec.Save(ev); err != nil {
				slog.Error("record", "profile", srv.name, "err", err)
			}
		}
		if !waha.ValidSessionName(ev.Session) {
			slog.Warn("evento senza sessione valida", "profile", srv.name, "event", ev.Event)
			return
		}
		// Il registratore ha già salvato l'evento originale; al frontend
		// arriva con i LID tradotti in numeri, come le chat in lista.
		lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		c := srv.base.WithSession(ev.Session)
		payload := srv.lids.PhonePayload(lctx, c, ev.Event, ev.Payload)
		payload = srv.book.NamePayload(lctx, c, ev.Event, payload)
		cancel()
		a.emit(ctx, "waha:event", ev.Event, config.AccountID(srv.name, ev.Session), payload)
	}, func(state string) {
		a.emit(ctx, "waha:ws", state, srv.name)
	})
}

func (a *App) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.ctx, 30*time.Second)
}

var (
	errSessionName = errors.New("nome di account non valido: lettere, cifre, - e _")
	errProfile     = errors.New("profilo sconosciuto")
)

// on è il client per l'account "profilo/sessione".
func (a *App) on(account string) (*server, *waha.Client, error) {
	profile, session := a.cfg.SplitAccount(account)
	srv := a.server(profile)
	if srv == nil {
		return nil, nil, errProfile
	}
	if !waha.ValidSessionName(session) {
		return nil, nil, errSessionName
	}
	if srv.session != "" && session != srv.session {
		return nil, nil, fmt.Errorf("la sessione %q non appartiene al profilo %q", session, profile)
	}
	return srv, srv.base.WithSession(session), nil
}

// Profiles elenca i nomi dei profili, nell'ordine del config.
func (a *App) Profiles() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	names := make([]string, len(a.profiles))
	for i, s := range a.profiles {
		names[i] = s.name
	}
	return names
}

// Account è una sessione WAHA con il profilo da cui viene.
type Account struct {
	ID      string `json:"id"` // "profilo/sessione"
	Profile string `json:"profile"`
	waha.SessionInfo
}

// ProfileSessions elenca gli account di un profilo, anche quelli fermi.
// Il frontend la chiama per ogni profilo in parallelo: un server lento o giù
// non fa aspettare gli account degli altri.
func (a *App) ProfileSessions(profile string) ([]Account, error) {
	srv := a.server(profile)
	if srv == nil {
		return nil, errProfile
	}
	ctx, cancel := a.call()
	defer cancel()
	list, err := srv.base.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Account, 0, len(list))
	for _, s := range list {
		if srv.session != "" && s.Name != srv.session {
			continue
		}
		out = append(out, Account{ID: config.AccountID(srv.name, s.Name), Profile: srv.name, SessionInfo: s})
	}
	return out, nil
}

// DefaultSession è l'account da aprire all'avvio: WAHA_SESSION se è
// impostata, altrimenti l'ultimo scelto nel selettore, altrimenti il config.
func (a *App) DefaultSession() string {
	if !a.cfg.SessionFromEnv {
		if last := config.LoadState().LastSession; last != "" {
			profile, _ := a.cfg.SplitAccount(last)
			if _, _, err := a.on(last); err == nil && !a.conflicts[strings.ToLower(profile)] {
				return a.account(last)
			}
		}
	}
	if a.fallback != nil {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if first := a.profiles[0]; first != a.fallback {
			return config.AccountID(first.name, first.session)
		}
	}
	return a.account(a.cfg.Session)
}

// account riscrive un identificativo nella forma completa "profilo/sessione".
func (a *App) account(id string) string {
	p, s := a.cfg.SplitAccount(id)
	return config.AccountID(p, s)
}

// RememberSession salva l'account scelto, per riaprirlo al prossimo avvio.
func (a *App) RememberSession(account string) error {
	if _, _, err := a.on(account); err != nil {
		return err
	}
	st := config.LoadState()
	if st.LastSession == account {
		return nil
	}
	st.LastSession = account
	return config.SaveState(st)
}

// CreateSession crea un nuovo account ("profilo/nome") e lo avvia: subito dopo la sessione
// chiede il QR o il codice di abbinamento.
func (a *App) CreateSession(account string) error {
	_, c, err := a.on(strings.TrimSpace(account))
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.CreateSession(ctx)
}

// Status restituisce lo stato della sessione scelta.
func (a *App) Status(account string) (*waha.SessionInfo, error) {
	_, c, err := a.on(account)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SessionInfo(ctx)
}

// StartSession avvia la sessione scelta, creandola se sul server non c'è.
func (a *App) StartSession(account string) error {
	_, c, err := a.on(account)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.EnsureStarted(ctx)
}

// RequestCode chiede il codice da digitare sul telefono al posto del QR.
func (a *App) RequestCode(account, phone string) (string, error) {
	srv, c, err := a.on(account)
	if err != nil {
		return "", err
	}
	srv.book.Forget(c.Session) // nuovo abbinamento: la rubrica vecchia non vale più
	ctx, cancel := a.call()
	defer cancel()
	return c.RequestCode(ctx, phone)
}

// QR restituisce il QR di abbinamento come data URL.
func (a *App) QR(account string) (string, error) {
	srv, c, err := a.on(account)
	if err != nil {
		return "", err
	}
	srv.book.Forget(c.Session) // nuovo abbinamento: la rubrica vecchia non vale più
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
func (a *App) Chats(account string, limit int) ([]waha.ChatSummary, error) {
	srv, c, err := a.on(account)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	chats, err := c.ChatsOverview(ctx, limit, 0)
	if err != nil {
		return nil, err
	}
	// I nomi vengono dalla rubrica (letta in blocco e tenuta in cache); se
	// la rubrica non si legge restano quelli dell'overview.
	srv.book.NameChats(ctx, c, &srv.lids, chats)
	if dir, err := os.UserCacheDir(); err == nil {
		c.CachePictures(ctx, filepath.Join(dir, "wsn", "pictures"), chats)
	} else {
		for i := range chats {
			chats[i].Picture = ""
		}
	}
	return chats, nil
}

// Messages restituisce gli ultimi messaggi di una chat, dal più vecchio.
func (a *App) Messages(account, chatID string, limit int) ([]waha.Message, error) {
	return a.MessagesPage(account, chatID, limit, 0)
}

// MessagesPage restituisce una pagina in ordine cronologico.
func (a *App) MessagesPage(account, chatID string, limit, offset int) ([]waha.Message, error) {
	srv, c, err := a.on(account)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	msgs, err := c.MessagesPage(ctx, chatID, limit, offset)
	if err != nil {
		return nil, err
	}
	srv.lids.PhoneMessages(ctx, c, msgs)
	srv.book.NameParticipants(ctx, c, msgs)
	// WAHA li dà dal più recente; la conversazione si legge dall'alto in basso.
	for i, j := 0, len(msgs)-1; i < j; i, j = i+1, j-1 {
		msgs[i], msgs[j] = msgs[j], msgs[i]
	}
	return msgs, nil
}

// SendText manda un messaggio.
func (a *App) SendText(account, chatID, text string) (*waha.Message, error) {
	_, c, err := a.on(account)
	if err != nil {
		return nil, err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SendText(ctx, chatID, strings.TrimRight(text, "\n"), "")
}

// MarkSeen segna la chat come letta.
func (a *App) MarkSeen(account, chatID string) error {
	_, c, err := a.on(account)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SendSeen(ctx, chatID)
}

// Typing accende o spegne "sta scrivendo...".
func (a *App) Typing(account, chatID string, on bool) error {
	_, c, err := a.on(account)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.Typing(ctx, chatID, on)
}

// SetPresence imposta "online" o "offline".
func (a *App) SetPresence(account, presence string) error {
	_, c, err := a.on(account)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SetPresence(ctx, presence)
}

// Recording dice se gli eventi vengono salvati su file, e dove.
func (a *App) Recording() string {
	return a.cfg.RecordDir
}

// SubscribePresence osserva un contatto dell'account selezionato.
func (a *App) SubscribePresence(account, chatID string) error {
	_, c, err := a.on(account)
	if err != nil {
		return err
	}
	ctx, cancel := a.call()
	defer cancel()
	return c.SubscribePresence(ctx, chatID)
}
