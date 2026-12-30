package waha

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPictureDiskCacheAndIsolation(t *testing.T) {
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
	var calls atomic.Int32
	owner := "alice"
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/sessions/") {
			fmt.Fprintf(w, `{"status":"WORKING","me":{"id":%q}}`, owner)
			return
		}
		calls.Add(1)
		if r.Header.Get("X-Api-Key") != "secret" {
			t.Error("missing same-origin key")
		}
		if fail {
			w.WriteHeader(500)
			return
		}
		w.Write(png)
	}))
	defer srv.Close()
	dir := t.TempDir()
	load := func() string {
		chats := []ChatSummary{{ID: "bob", Picture: srv.URL + "/photo"}}
		New(srv.URL, "secret", "session").CachePictures(context.Background(), dir, chats)
		return chats[0].Picture
	}
	if !strings.HasPrefix(load(), "data:image/png;base64,") {
		t.Fatal("missing photo")
	}
	if load() == "" || calls.Load() != 1 {
		t.Fatal("disk cache not reused by new client")
	}
	files, _ := os.ReadDir(dir)
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(filepath.Join(dir, files[0].Name()), old, old)
	fail = true
	if load() == "" {
		t.Fatal("stale image lost on outage")
	}
	owner = "other"
	if load() != "" {
		t.Fatal("image leaked across owners")
	}
	owner = "alice"
	os.WriteFile(filepath.Join(dir, files[0].Name()), []byte("broken"), 0600)
	if load() != "" {
		t.Fatal("corrupt cache returned")
	}
}

func TestPictureExternalKeyAndRedirect(t *testing.T) {
	var externalCalls atomic.Int32
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalCalls.Add(1)
		if r.Header.Get("X-Api-Key") != "" {
			t.Error("key leaked")
		}
		w.Write([]byte("invalid image"))
	}))
	defer external.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, external.URL, 302) }))
	defer origin.Close()
	c := New(origin.URL, "secret", "s")
	if c.fetchPicture(context.Background(), origin.URL) != nil || externalCalls.Load() != 0 {
		t.Fatal("redirect followed")
	}
	if c.fetchPicture(context.Background(), external.URL) != nil || externalCalls.Load() != 1 {
		t.Fatal("external invalid response")
	}
	if pictureData(make([]byte, (2<<20)+1)) != "" || pictureData([]byte("<svg/>")) != "" {
		t.Fatal("unsafe image accepted")
	}
}
