package waha

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// I LID (…@lid) sono identificativi anonimi che WhatsApp usa al posto del
// numero, soprattutto per contatti business o fuori rubrica. WAHA mette le
// chat sotto il numero (…@c.us) ma nei messaggi e negli eventi il mittente
// può arrivare come LID: senza traduzione lo stesso contatto sembra due chat
// diverse, e il LID viene mostrato come se fosse un numero di telefono.

// IsLID dice se jid è un LID.
func IsLID(jid string) bool { return strings.HasSuffix(jid, "@lid") }

// PhoneForLID chiede a WAHA il numero (…@c.us) che corrisponde a un LID.
// Restituisce "" se WAHA non lo conosce.
func (c *Client) PhoneForLID(ctx context.Context, lid string) (string, error) {
	var out struct {
		LID string  `json:"lid"`
		PN  *string `json:"pn"`
	}
	if err := c.do(ctx, http.MethodGet, c.sp("/api/%s/lids/%s", url.PathEscape(lid)), nil, nil, &out); err != nil {
		return "", err
	}
	if out.PN == nil {
		return "", nil
	}
	return *out.PN, nil
}

// LIDResolver traduce i LID in numeri e ricorda le risposte, per sessione:
// la corrispondenza non cambia, e senza cache ogni messaggio costerebbe una
// chiamata a WAHA. Ricorda per poco anche i fallimenti (LID sconosciuto,
// WAHA giù): gli eventi passano da qui uno alla volta, e una richiesta
// ripetuta per ogni messaggio dello stesso LID li rallenterebbe tutti.
type LIDResolver struct {
	mu    sync.Mutex
	known map[string]lidEntry // "sessione\x00lid"
}

type lidEntry struct {
	pn    string    // "" = non risolto
	until time.Time // solo per i fallimenti: dopo si riprova
}

const (
	lidLookupTimeout = 2 * time.Second
	lidRetryAfter    = time.Minute
)

// Resolve restituisce il numero per lid, oppure lid stesso se non si sa.
func (r *LIDResolver) Resolve(ctx context.Context, c *Client, lid string) string {
	key := c.Session + "\x00" + lid
	r.mu.Lock()
	e, ok := r.known[key]
	r.mu.Unlock()
	if ok && (e.pn != "" || time.Now().Before(e.until)) {
		if e.pn == "" {
			return lid
		}
		return e.pn
	}
	lctx, cancel := context.WithTimeout(ctx, lidLookupTimeout)
	pn, err := c.PhoneForLID(lctx, lid)
	cancel()
	e = lidEntry{pn: pn}
	if err != nil || pn == "" {
		e = lidEntry{until: time.Now().Add(lidRetryAfter)}
	}
	r.mu.Lock()
	if r.known == nil {
		r.known = map[string]lidEntry{}
	}
	r.known[key] = e
	r.mu.Unlock()
	if e.pn == "" {
		return lid
	}
	return e.pn
}

// PhoneMessages sostituisce i LID di mittente, destinatario e partecipante
// con i numeri, quando sono noti. Ogni LID diverso costa al più una richiesta.
func (r *LIDResolver) PhoneMessages(ctx context.Context, c *Client, msgs []Message) {
	done := map[string]string{}
	for i := range msgs {
		for _, p := range []*string{&msgs[i].From, &msgs[i].To, &msgs[i].Participant} {
			if !IsLID(*p) {
				continue
			}
			pn, ok := done[*p]
			if !ok {
				pn = r.Resolve(ctx, c, *p)
				done[*p] = pn
			}
			*p = pn
		}
	}
}

// PhonePayload fa lo stesso sul payload di un evento, lasciando intatto
// tutto il resto. Tocca solo i campi che contengono un JID: from, to,
// participant e, per presence.update, id e presences[].participant (negli
// altri eventi id è l'id del messaggio e non va cambiato).
func (r *LIDResolver) PhonePayload(ctx context.Context, c *Client, event string, payload json.RawMessage) json.RawMessage {
	if !bytes.Contains(payload, []byte("@lid")) {
		return payload
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber() // timestamp e id numerici restano identici
	if err := dec.Decode(&m); err != nil {
		return payload
	}
	fix := func(obj map[string]any, keys ...string) {
		for _, k := range keys {
			if s, ok := obj[k].(string); ok && IsLID(s) {
				obj[k] = r.Resolve(ctx, c, s)
			}
		}
	}
	fix(m, "from", "to", "participant")
	if event == "presence.update" {
		fix(m, "id")
		if list, ok := m["presences"].([]any); ok {
			for _, p := range list {
				if obj, ok := p.(map[string]any); ok {
					fix(obj, "participant")
				}
			}
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return payload
	}
	return out
}
