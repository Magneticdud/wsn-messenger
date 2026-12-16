// Package recorder salva ogni evento WAHA grezzo su file, uno per evento,
// così i payload veri diventano fixture per i test (vedi CopyaGo #1232/#1234).
package recorder

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"wsn/internal/waha"
)

// Recorder scrive in Dir/<AAAA-MM-GG>/<ora>_<evento>_<id>.json.
type Recorder struct {
	Dir    string
	mu     sync.Mutex
	n      int
	recent []recordedMessage
}

type recordedMessage struct {
	key         [32]byte
	event, path string
	at          time.Time
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Save scrive l'evento indentato. Non fallisce mai in modo rumoroso per chi
// chiama: restituisce l'errore e basta.
func (r *Recorder) Save(ev waha.Event) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Solo le due notifiche equivalenti: sessione e payload completo devono
	// coincidere. La finestra e il limite mantengono la memoria limitata.
	var key [32]byte
	paired := ev.Event == "message" || ev.Event == "message.any"
	if paired {
		var payload bytes.Buffer
		var identity struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(ev.Payload, &identity) != nil || identity.ID == "" || json.Compact(&payload, ev.Payload) != nil {
			paired = false
		} else {
			key = sha256.Sum256(append([]byte(ev.Session+"\x00"), payload.Bytes()...))
			for i, old := range r.recent {
				if old.key == key && old.event != ev.Event && time.Since(old.at) < time.Minute {
					r.recent = append(r.recent[:i], r.recent[i+1:]...)
					return old.path, nil
				}
			}
		}
	}
	r.n++
	n := r.n

	t := time.Now()
	if ev.Timestamp > 0 {
		t = time.UnixMilli(ev.Timestamp)
	}
	day := filepath.Join(r.Dir, t.Format("2006-01-02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		return "", err
	}
	id := ev.ID
	if id == "" {
		id = fmt.Sprintf("n%06d", n)
	}
	name := fmt.Sprintf("%s_%s_%s.json", t.Format("150405.000"),
		unsafe.ReplaceAllString(ev.Event, "-"), unsafe.ReplaceAllString(id, "-"))

	var buf bytes.Buffer
	if err := json.Indent(&buf, ev.Raw, "", "  "); err != nil {
		buf.Reset()
		buf.Write(ev.Raw)
	}
	buf.WriteByte('\n')
	path := filepath.Join(day, name)
	// 0600: dentro ci sono numeri e messaggi veri.
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		return path, err
	}
	if paired {
		if len(r.recent) >= 1024 {
			r.recent = r.recent[1:]
		}
		r.recent = append(r.recent, recordedMessage{key, ev.Event, path, time.Now()})
	}
	return path, nil
}
