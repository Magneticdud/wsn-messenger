package waha

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// Event è l'involucro comune a webhook e WebSocket di WAHA.
// Raw contiene il messaggio esattamente come è arrivato.
type Event struct {
	ID        string          `json:"id"`
	Timestamp int64           `json:"timestamp"` // millisecondi Unix
	Event     string          `json:"event"`     // message, message.ack, session.status, ...
	Session   string          `json:"session"`
	Engine    string          `json:"engine"`
	Me        *Me             `json:"me,omitempty"`
	Payload   json.RawMessage `json:"payload"`
	Raw       json.RawMessage `json:"-"`
}

// EventsURL costruisce l'indirizzo ws(s)://.../ws per la sessione.
// events vuoto vuol dire "*"; WAHA esclude engine.event da "*", va chiesto a parte.
func (c *Client) EventsURL(events ...string) (string, error) {
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	q := url.Values{"session": {c.Session}}
	if len(events) == 0 {
		events = []string{"*"}
	}
	for _, e := range events {
		q.Add("events", e)
	}
	// Il WebSocket del browser non manda header: WAHA accetta la chiave anche in query.
	// Qui siamo in Go e potremmo usare l'header, ma la query funziona con tutte le versioni.
	if c.APIKey != "" {
		q.Set("x-api-key", c.APIKey)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Listen resta collegato al WebSocket degli eventi finché ctx non viene
// annullato, riconnettendosi con backoff. Ogni evento va a handle.
// onState riceve "connecting", "connected" o "disconnected: <errore>"; può essere nil.
func (c *Client) Listen(ctx context.Context, handle func(Event), onState func(string), events ...string) error {
	wsURL, err := c.EventsURL(events...)
	if err != nil {
		return err
	}
	if onState == nil {
		onState = func(string) {}
	}
	backoff := time.Second
	for {
		onState("connecting")
		err := c.listenOnce(ctx, wsURL, handle, func() {
			backoff = time.Second
			onState("connected")
		})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		onState("disconnected: " + errString(err))
		slog.Warn("waha ws disconnected", "err", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (c *Client) listenOnce(ctx context.Context, wsURL string, handle func(Event), connected func()) error {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 20) // i payload con media in base64 possono essere grossi
	connected()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var ev Event
		if err := json.Unmarshal(data, &ev); err != nil {
			slog.Warn("waha ws: evento non JSON", "err", err, "len", len(data))
			continue
		}
		ev.Raw = json.RawMessage(data)
		handle(ev)
	}
}

func errString(err error) string {
	if err == nil {
		return "chiuso"
	}
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		return ce.Error()
	}
	return err.Error()
}
