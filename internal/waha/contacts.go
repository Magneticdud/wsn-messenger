package waha

import (
	"context"
	"strings"
	"sync"
	"time"
)

// ContactBook ricorda la rubrica di ogni sessione: una lettura in blocco di
// /api/contacts/all vale per qualche minuto, così il refresh della lista chat
// non costa una chiamata per contatto, e nemmeno una per refresh.
// Se WAHA non risponde si tiene l'ultima rubrica buona (anche scaduta) e si
// riprova dopo poco; senza rubrica la lista usa i nomi dell'overview.
type ContactBook struct {
	mu      sync.Mutex
	entries map[string]*bookEntry // per sessione
	gen     map[string]uint64     // per sessione: sale a ogni Forget
	now     func() time.Time      // per i test; nil = time.Now
}

type bookEntry struct {
	names map[string]contactNames
	until time.Time // fino a quando vale; poi si rilegge
}

type contactNames struct{ name, push string }

const (
	contactsTTL        = 5 * time.Minute
	contactsRetryAfter = 30 * time.Second
	contactsTimeout    = 10 * time.Second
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
	if b.gen == nil {
		b.gen = map[string]uint64{}
	}
	b.gen[session]++
}

func (b *ContactBook) load(ctx context.Context, c *Client) map[string]contactNames {
	b.mu.Lock()
	e := b.entries[c.Session]
	gen := b.gen[c.Session]
	b.mu.Unlock()
	if e != nil && b.clock().Before(e.until) {
		return e.names
	}
	lctx, cancel := context.WithTimeout(ctx, contactsTimeout)
	list, err := c.Contacts(lctx)
	cancel()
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
		return nil
	}
	cur := b.entries[c.Session]
	var fresh *bookEntry
	if err != nil {
		// Un'altra lettura può aver già installato una rubrica buona: si tiene.
		if cur != nil && cur.names != nil && b.clock().Before(cur.until) {
			return cur.names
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
	return fresh.names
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
	book := b.load(ctx, c)
	for i := range chats {
		ch := &chats[i]
		if strings.HasSuffix(ch.ID, "@g.us") {
			continue
		}
		n, ok := book[ch.ID]
		// Solo con una rubrica in cui cercare, e finché il contesto vale: un
		// errore di contesto scaduto finirebbe nella cache condivisa dei LID.
		if !ok && len(book) > 0 && IsLID(ch.ID) && lids != nil && ctx.Err() == nil {
			n, ok = book[lids.Resolve(ctx, c, ch.ID)]
		}
		switch {
		case n.name != "":
			ch.Name = n.name
		case strings.TrimSpace(ch.Name) != "":
		case n.push != "":
			ch.Name = n.push
		}
	}
}
