package waha

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// ContactBook ricorda la rubrica di ogni sessione: una lettura in blocco di
// /api/contacts/all vale per qualche minuto, così il refresh della lista chat
// non costa una chiamata per contatto, e nemmeno una per refresh.
// Dopo aver verificato il telefono abbinato con SessionInfo, se la lettura
// dei contatti fallisce si tiene l'ultima rubrica buona (anche scaduta) e si
// riprova dopo poco; senza rubrica la lista usa i nomi dell'overview.
type ContactBook struct {
	mu      sync.Mutex
	entries map[string]*bookEntry // per sessione
	gen     map[string]uint64     // per sessione: sale a ogni Forget
	retry   map[string]time.Time  // verifica identità fallita: nessun nome fino al retry
	owners  map[string]string     // identità del telefono per sessione
	now     func() time.Time      // per i test; nil = time.Now
}

type bookEntry struct {
	names map[string]contactNames
	until time.Time // fino a quando vale; poi si rilegge
}

type contactNames struct{ name, push string }

func (n contactNames) displayName() string {
	if n.name != "" {
		return n.name
	}
	return n.push
}

const (
	contactsTTL        = 5 * time.Minute
	contactsRetryAfter = 30 * time.Second
	contactsTimeout    = 10 * time.Second
	identityTimeout    = 250 * time.Millisecond
	identityRetryAfter = 5 * time.Second
)

func (b *ContactBook) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// Forget scarta la rubrica di una sessione e fa ignorare le letture già in
// volo: va chiamato quando la sessione sta per essere riabbinata, perché la
// rubrica vecchia è quella del telefono precedente.
func (b *ContactBook) Forget(session string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.entries, session)
	delete(b.retry, session)
	if b.gen == nil {
		b.gen = map[string]uint64{}
	}
	b.gen[session]++
}

// identity limita il costo del controllo sul lettore eventi seriale. Il cooldown
// non autorizza mai a usare la rubrica senza aver verificato il telefono.
func (b *ContactBook) identity(ctx context.Context, c *Client, gen uint64) (*SessionInfo, error) {
	vctx, cancel := context.WithTimeout(ctx, identityTimeout)
	info, err := c.SessionInfo(vctx)
	cancel()
	if err != nil || info.Me == nil || info.Me.ID == "" {
		b.mu.Lock()
		if b.gen[c.Session] == gen {
			if b.retry == nil {
				b.retry = make(map[string]time.Time)
			}
			b.retry[c.Session] = b.clock().Add(identityRetryAfter)
			if b.gen == nil {
				b.gen = make(map[string]uint64)
			}
			b.gen[c.Session]++
		}
		b.mu.Unlock()
	}
	return info, err
}

func (b *ContactBook) load(ctx context.Context, c *Client) (map[string]contactNames, uint64) {
	b.mu.Lock()
	gen := b.gen[c.Session]
	if b.clock().Before(b.retry[c.Session]) {
		b.mu.Unlock()
		return nil, gen
	}
	b.mu.Unlock()
	info, err := b.identity(ctx, c, gen)
	b.mu.Lock()
	if b.gen[c.Session] != gen {
		b.mu.Unlock()
		return nil, gen
	}
	if err != nil || info.Me == nil || info.Me.ID == "" {
		// Senza identità verificata non esporre nomi privati dalla cache.
		b.mu.Unlock()
		return nil, gen
	}
	if b.owners == nil {
		b.owners = make(map[string]string)
	}
	if b.owners[c.Session] != info.Me.ID {
		delete(b.entries, c.Session)
		if b.gen == nil {
			b.gen = make(map[string]uint64)
		}
		b.gen[c.Session]++
		gen = b.gen[c.Session]
		b.owners[c.Session] = info.Me.ID
	}
	e := b.entries[c.Session]
	b.mu.Unlock()
	if e != nil && b.clock().Before(e.until) {
		return e.names, gen
	}
	deadline := time.Now().Add(contactsTimeout)
	if callerDeadline, ok := ctx.Deadline(); ok && callerDeadline.Add(-identityTimeout).Before(deadline) {
		// Riserva il budget della verifica anche per gli eventi (deadline 5s).
		deadline = callerDeadline.Add(-identityTimeout)
	}
	if !deadline.After(time.Now()) {
		return nil, gen
	}
	lctx, cancel := context.WithDeadline(ctx, deadline)
	list, err := c.Contacts(lctx)
	// Il telefono può cambiare anche durante la richiesta della rubrica.
	cancel()
	verified, verifyErr := b.identity(ctx, c, gen)
	if verifyErr != nil || verified.Me == nil || verified.Me.ID != info.Me.ID {
		if verifyErr == nil && verified.Me != nil && verified.Me.ID != "" && verified.Me.ID != info.Me.ID {
			b.mu.Lock()
			if b.gen[c.Session] == gen {
				// Anche un cambio temporaneo A-B-A invalida le letture sorelle.
				delete(b.entries, c.Session)
				delete(b.retry, c.Session)
				if b.gen == nil {
					b.gen = make(map[string]uint64)
				}
				b.gen[c.Session]++
			}
			b.mu.Unlock()
		}
		return nil, gen
	}
	var names map[string]contactNames
	if err == nil {
		names = make(map[string]contactNames, len(list))
		for _, ct := range list {
			if ct.ID != "" {
				names[ct.ID] = contactNames{strings.TrimSpace(ct.Name), strings.TrimSpace(ct.Pushname)}
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen[c.Session] != gen {
		// Dopo Forget: il risultato appartiene al vecchio abbinamento.
		return nil, gen
	}
	cur := b.entries[c.Session]
	var fresh *bookEntry
	if err != nil {
		// Un'altra lettura può aver già installato una rubrica buona: si tiene.
		if cur != nil && cur.names != nil && b.clock().Before(cur.until) {
			return cur.names, gen
		}
		// Rubrica vecchia meglio di niente; senza, un'entry vuota che
		// impedisce di martellare WAHA a ogni refresh.
		fresh = &bookEntry{until: b.clock().Add(contactsRetryAfter)}
		if cur != nil {
			fresh.names = cur.names
		}
	} else {
		fresh = &bookEntry{names: names, until: b.clock().Add(contactsTTL)}
	}
	if b.entries == nil {
		b.entries = map[string]*bookEntry{}
	}
	b.entries[c.Session] = fresh
	return fresh.names, gen
}

// NameChats mette in ogni chat il nome da mostrare: quello in rubrica, poi
// quello dell'overview, poi il pushname del contatto. Se non c'è nulla resta
// vuoto e il frontend mostra il numero. I gruppi non sono nella rubrica e
// restano com'erano. Un chat id LID che non è in rubrica viene tradotto in
// numero (con la cache dei LID, che costa al più una chiamata per LID) e
// cercato di nuovo.
func (b *ContactBook) NameChats(ctx context.Context, c *Client, lids *LIDResolver, chats []ChatSummary) {
	if len(chats) == 0 {
		return
	}
	book, gen := b.load(ctx, c)
	resolved := append([]ChatSummary(nil), chats...)
	resolvedLID := false
	for i := range resolved {
		ch := &resolved[i]
		if strings.HasSuffix(ch.ID, "@g.us") {
			continue
		}
		n, ok := book[ch.ID]
		// Solo con una rubrica in cui cercare, e finché il contesto vale: un
		// errore di contesto scaduto finirebbe nella cache condivisa dei LID.
		if !ok && len(book) > 0 && IsLID(ch.ID) && lids != nil && ctx.Err() == nil {
			resolvedLID = true
			n, ok = book[lids.Resolve(ctx, c, ch.ID)]
		}
		switch {
		case n.name != "":
			ch.Name = n.name
		case strings.TrimSpace(ch.Name) != "":
		default:
			ch.Name = n.displayName()
		}
	}
	// Ricontrolla il telefono dopo le risoluzioni LID, prima di esporre nomi.
	if resolvedLID {
		verified, err := b.identity(ctx, c, gen)
		if err != nil || verified.Me == nil || verified.Me.ID == "" {
			return
		}
		b.mu.Lock()
		if b.gen[c.Session] == gen && b.owners[c.Session] != verified.Me.ID {
			delete(b.entries, c.Session)
			b.gen[c.Session]++
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen[c.Session] == gen {
		copy(chats, resolved)
	}
}

// NameParticipants aggiunge ai messaggi di gruppo il nome del partecipante,
// usando la rubrica già caricata una volta per sessione.
func (b *ContactBook) NameParticipants(ctx context.Context, c *Client, msgs []Message) {
	needsBook := false
	for i := range msgs {
		m := &msgs[i]
		chat := m.From
		if m.FromMe {
			chat = m.To
		}
		if strings.HasSuffix(chat, "@g.us") && m.Participant != "" && !m.FromMe {
			needsBook = true
			break
		}
	}
	if !needsBook {
		return
	}
	book, gen := b.load(ctx, c)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen[c.Session] != gen {
		return
	}
	for i := range msgs {
		m := &msgs[i]
		if m.FromMe || m.Participant == "" || !strings.HasSuffix(m.From, "@g.us") {
			continue
		}
		m.ParticipantName = book[m.Participant].displayName()
	}
}

// ParticipantName cerca nella rubrica il nome di un singolo partecipante.
func (b *ContactBook) ParticipantName(ctx context.Context, c *Client, participant string) string {
	if participant == "" {
		return ""
	}
	book, gen := b.load(ctx, c)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.gen[c.Session] != gen {
		return ""
	}
	return book[participant].displayName()
}

// NamePayload arricchisce gli eventi message con il nome del partecipante di
// gruppo. Se non c'è nulla da aggiungere restituisce gli stessi byte ricevuti.
func (b *ContactBook) NamePayload(ctx context.Context, c *Client, event string, payload json.RawMessage) json.RawMessage {
	if (event != "message" && event != "message.any") || !bytes.Contains(payload, []byte("@g.us")) {
		return payload
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return payload
	}
	fromMe, _ := m["fromMe"].(bool)
	from, _ := m["from"].(string)
	to, _ := m["to"].(string)
	participant, _ := m["participant"].(string)
	chat := from
	if fromMe {
		chat = to
	}
	if !strings.HasSuffix(chat, "@g.us") || fromMe || participant == "" {
		return payload
	}
	name := b.ParticipantName(ctx, c, participant)
	if name == "" {
		return payload
	}
	m["participantName"] = name
	out, err := json.Marshal(m)
	if err != nil {
		return payload
	}
	return out
}
