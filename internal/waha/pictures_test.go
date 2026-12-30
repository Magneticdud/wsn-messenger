package waha

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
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
	png := validPicture(t)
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

func validPicture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPictureRejectsTruncationAndOversize(t *testing.T) {
	good := validPicture(t)
	if pictureData(good) == "" {
		t.Fatal("valid image rejected")
	}
	for _, data := range [][]byte{good[:8], good[:len(good)-10]} {
		if pictureData(data) != "" {
			t.Fatal("truncated image accepted")
		}
	}
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 4097, 1)))
	if pictureData(b.Bytes()) != "" {
		t.Fatal("oversized dimensions accepted")
	}
}

func TestPictureCacheSurvivesBusyDownloads(t *testing.T) {
	good := validPicture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/sessions/") {
			fmt.Fprint(w, `{"status":"WORKING","me":{"id":"alice"}}`)
			return
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	dir := t.TempDir()
	chats := make([]ChatSummary, 100)
	for i := range chats {
		chats[i] = ChatSummary{ID: fmt.Sprint(i), Picture: srv.URL + "/photo"}
		if i < 4 {
			continue
		}
		key := fmt.Sprintf("%x", sha256.Sum256([]byte(srv.URL+"\x00s\x00alice\x00"+chats[i].ID+"\x00"+chats[i].Picture)))
		path := filepath.Join(dir, key)
		os.WriteFile(path, good, 0600)
		if i%2 == 0 {
			old := time.Now().Add(-25 * time.Hour)
			os.Chtimes(path, old, old)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	New(srv.URL, "", "s").CachePictures(ctx, dir, chats)
	for i := 4; i < len(chats); i++ {
		if chats[i].Picture == "" {
			t.Fatalf("cached contact %d lost", i)
		}
	}
}

func TestPictureInvalidRefreshPreservesDisk(t *testing.T) {
	good := validPicture(t)
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/sessions/") {
			fmt.Fprint(w, `{"status":"WORKING","me":{"id":"alice"}}`)
			return
		}
		if broken {
			w.Write(good[:8])
		} else {
			w.Write(good)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	load := func() string {
		chats := []ChatSummary{{ID: "bob", Picture: srv.URL + "/photo"}}
		New(srv.URL, "", "s").CachePictures(context.Background(), dir, chats)
		return chats[0].Picture
	}
	want := load()
	files, _ := os.ReadDir(dir)
	path := filepath.Join(dir, files[0].Name())
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(path, old, old)
	broken = true
	if got := load(); got != want {
		t.Fatal("fallback replaced")
	}
	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, good) {
		t.Fatal("disk replaced")
	}
}
