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

func (b *ContactBook) load(ctx context.Context, c *Client) map[string]contactNames {
	b.mu.Lock()
	e := b.entries[c.Session]
	b.mu.Unlock()
	if e != nil && b.clock().Before(e.until) {
		return e.names
	}
	lctx, cancel := context.WithTimeout(ctx, contactsTimeout)
	list, err := c.Contacts(lctx)
	cancel()
	var fresh *bookEntry
	if err != nil {
		// Rubrica vecchia meglio di niente; senza, un'entry vuota che
		// impedisce di martellare WAHA a ogni refresh.
		fresh = &bookEntry{until: b.clock().Add(contactsRetryAfter)}
		if e != nil {
			fresh.names = e.names
		}
	} else {
		names := make(map[string]contactNames, len(list))
		for _, ct := range list {
			if ct.ID != "" {
				names[ct.ID] = contactNames{strings.TrimSpace(ct.Name), strings.TrimSpace(ct.Pushname)}
			}
		}
		fresh = &bookEntry{names: names, until: b.clock().Add(contactsTTL)}
	}
	b.mu.Lock()
	if b.entries == nil {
		b.entries = map[string]*bookEntry{}
	}
	b.entries[c.Session] = fresh
	b.mu.Unlock()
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
		if !ok && IsLID(ch.ID) && lids != nil {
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
