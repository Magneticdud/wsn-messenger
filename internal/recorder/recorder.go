// Package recorder salva ogni evento WAHA grezzo su file, uno per evento,
// così i payload veri diventano fixture per i test (vedi CopyaGo #1232/#1234).
package recorder

import (
	"bytes"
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
	Dir string
	mu  sync.Mutex
	n   int
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Save scrive l'evento indentato. Non fallisce mai in modo rumoroso per chi
// chiama: restituisce l'errore e basta.
func (r *Recorder) Save(ev waha.Event) (string, error) {
	r.mu.Lock()
	r.n++
	n := r.n
	r.mu.Unlock()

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
	return path, os.WriteFile(path, buf.Bytes(), 0o600)
}
