// Package waha parla con WAHA (WhatsApp HTTP API): REST per i comandi,
// WebSocket per gli eventi. I tipi sono volutamente parziali: tengono i
// campi che usa wsn e conservano il JSON grezzo, perché lo scopo del
// progetto è anche scoprire come sono fatti davvero i payload.
package waha

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client è un client REST minimale per una sessione WAHA.
type Client struct {
	BaseURL string // es. http://localhost:3000
	APIKey  string // header X-Api-Key; vuoto se WAHA non lo richiede
	Session string // nome della sessione, es. "default"
	HTTP    *http.Client
}

// Il traffico HTTP locale contiene chiavi in chiaro: non inoltrarlo a HTTP_PROXY.
var directTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}()

// New crea un client con timeout ragionevoli.
func New(baseURL, apiKey, session string) *Client {
	h := &http.Client{Timeout: 30 * time.Second}
	if u, err := url.Parse(baseURL); err == nil && u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if strings.EqualFold(u.Hostname(), "localhost") || ip.IsLoopback() || ip.IsPrivate() {
			h.Transport = directTransport
		}
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		APIKey:  apiKey,
		Session: session,
		HTTP:    h,
	}
}

// APIError è una risposta non 2xx di WAHA.
type APIError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("waha %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Body)
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.APIKey != "" {
		req.Header.Set("X-Api-Key", c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: strings.TrimSpace(string(data))}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func (c *Client) sp(format string, args ...any) string {
	return fmt.Sprintf(format, append([]any{url.PathEscape(c.Session)}, args...)...)
}

// Me è l'account collegato alla sessione.
type Me struct {
	ID       string `json:"id"`
	LID      string `json:"lid,omitempty"`
	PushName string `json:"pushName"`
}

// SessionInfo è lo stato di una sessione (GET /api/sessions/{session}).
type SessionInfo struct {
	Name   string `json:"name"`
	Status string `json:"status"` // STOPPED, STARTING, SCAN_QR_CODE, WORKING, FAILED, ...
	Me     *Me    `json:"me"`
	Engine struct {
		Engine string `json:"engine"`
	} `json:"engine"`
}

// SessionInfo legge lo stato della sessione configurata.
func (c *Client) SessionInfo(ctx context.Context) (*SessionInfo, error) {
	var s SessionInfo
	err := c.do(ctx, http.MethodGet, c.sp("/api/sessions/%s"), nil, nil, &s)
	return &s, err
}

// StartSession avvia la sessione (se è ferma).
func (c *Client) StartSession(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, c.sp("/api/sessions/%s/start"), nil, nil, nil)
}

// QR restituisce il QR di abbinamento come PNG in base64.
func (c *Client) QR(ctx context.Context) (mimetype, data string, err error) {
	var f struct {
		Mimetype string `json:"mimetype"`
		Data     string `json:"data"`
	}
	err = c.do(ctx, http.MethodGet, c.sp("/api/%s/auth/qr"), url.Values{"format": {"image"}}, nil, &f)
	return f.Mimetype, f.Data, err
}

// ChatSummary è una voce di /chats/overview.
type ChatSummary struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Picture     string          `json:"picture"`
	LastMessage json.RawMessage `json:"lastMessage"`
}

// ChatsOverview elenca le chat con nome, foto e ultimo messaggio.
func (c *Client) ChatsOverview(ctx context.Context, limit, offset int) ([]ChatSummary, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	var out []ChatSummary
	err := c.do(ctx, http.MethodGet, c.sp("/api/%s/chats/overview"), q, nil, &out)
	return out, err
}

// Message è un messaggio WAHA (schema WAMessage), con il grezzo in Raw.
type Message struct {
	ID          string `json:"id"`
	Timestamp   int64  `json:"timestamp"`
	From        string `json:"from"`
	To          string `json:"to"`
	FromMe      bool   `json:"fromMe"`
	Participant string `json:"participant,omitempty"`
	// ParticipantName è calcolato da wsn dalla rubrica; non arriva da WAHA.
	ParticipantName string          `json:"participantName,omitempty"`
	Body            string          `json:"body"`
	HasMedia        bool            `json:"hasMedia"`
	Media           json.RawMessage `json:"media,omitempty"`
	Ack             int             `json:"ack"`
	AckName         string          `json:"ackName"`
	ReplyTo         json.RawMessage `json:"replyTo,omitempty"`
}

// Messages legge gli ultimi messaggi di una chat, senza scaricare i media.
func (c *Client) Messages(ctx context.Context, chatID string, limit int) ([]Message, error) {
	return c.MessagesPage(ctx, chatID, limit, 0)
}

// MessagesPage legge una pagina della cronologia, dalla più recente.
func (c *Client) MessagesPage(ctx context.Context, chatID string, limit, offset int) ([]Message, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}, "downloadMedia": {"false"}}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var out []Message
	err := c.do(ctx, http.MethodGet, c.sp("/api/%s/chats/%s/messages", url.PathEscape(chatID)), q, nil, &out)
	return out, err
}

// SendText manda un messaggio di testo; replyTo è opzionale.
func (c *Client) SendText(ctx context.Context, chatID, text, replyTo string) (*Message, error) {
	body := map[string]any{"session": c.Session, "chatId": chatID, "text": text}
	if replyTo != "" {
		body["reply_to"] = replyTo
	}
	var m Message
	err := c.do(ctx, http.MethodPost, "/api/sendText", nil, body, &m)
	if err != nil {
		return nil, err
	}
	// WAHA può confermare l'invio con il solo ID.
	m.FromMe, m.To = true, chatID
	if m.Body == "" {
		m.Body = text
	}
	if m.Timestamp == 0 {
		m.Timestamp = time.Now().Unix()
	}
	return &m, nil
}

// SendSeen segna come letti i messaggi non letti della chat.
func (c *Client) SendSeen(ctx context.Context, chatID string) error {
	return c.do(ctx, http.MethodPost, "/api/sendSeen", nil,
		map[string]any{"session": c.Session, "chatId": chatID}, nil)
}

// Typing mostra o toglie "sta scrivendo..." nella chat.
func (c *Client) Typing(ctx context.Context, chatID string, on bool) error {
	path := "/api/stopTyping"
	if on {
		path = "/api/startTyping"
	}
	return c.do(ctx, http.MethodPost, path, nil,
		map[string]any{"session": c.Session, "chatId": chatID}, nil)
}

// SetPresence imposta la presenza globale: "online" o "offline".
func (c *Client) SetPresence(ctx context.Context, presence string) error {
	return c.do(ctx, http.MethodPost, c.sp("/api/%s/presence"), nil,
		map[string]any{"presence": presence}, nil)
}

// Contact è una voce della rubrica (GET /api/contacts/all). Name è il nome
// salvato in rubrica, Pushname quello che il contatto si è dato da solo.
// L'OpenAPI non descrive la risposta di questo endpoint: i campi sono quelli
// che WAHA restituisce in pratica (vedi testdata/contacts_all.json).
type Contact struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Pushname string `json:"pushname"`
}

// Contacts legge in blocco la rubrica della sessione. L'endpoint vuole la
// sessione nella query (non nel path) e senza limit restituisce tutto.
func (c *Client) Contacts(ctx context.Context) ([]Contact, error) {
	q := url.Values{"session": {c.Session}}
	var out []Contact
	err := c.do(ctx, http.MethodGet, "/api/contacts/all", q, nil, &out)
	return out, err
}

// SubscribePresence richiede gli aggiornamenti di presenza del contatto.
func (c *Client) SubscribePresence(ctx context.Context, chatID string) error {
	return c.do(ctx, http.MethodPost, c.sp("/api/%s/presence/%s/subscribe", url.PathEscape(chatID)), nil, nil, nil)
}
