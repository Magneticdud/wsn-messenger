package waha

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
)

// CachePictures replaces remote picture URLs with local image data. Identity is
// verified before reading disk: a session name can be reused by another phone.
func (c *Client) CachePictures(ctx context.Context, dir string, chats []ChatSummary) {
	remotes := make([]string, len(chats))
	hasPicture := false
	for i := range chats {
		remotes[i], chats[i].Picture = chats[i].Picture, ""
		hasPicture = hasPicture || remotes[i] != ""
	}
	if !hasPicture {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	info, err := c.SessionInfo(ctx)
	if err != nil || info.Status != "WORKING" || info.Me == nil || info.Me.ID == "" {
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i := range chats {
		if remotes[i] == "" {
			continue
		}
		wg.Add(1)
		go func(chat *ChatSummary, remote string) {
			defer wg.Done()
			key := fmt.Sprintf("%x", sha256.Sum256([]byte(c.BaseURL+"\x00"+c.Session+"\x00"+info.Me.ID+"\x00"+chat.ID+"\x00"+remote)))
			path := filepath.Join(dir, key)
			var data []byte
			if f, err := os.Open(path); err == nil {
				data, _ = io.ReadAll(io.LimitReader(f, (2<<20)+1))
				f.Close()
			}
			cached := pictureData(data)
			chat.Picture = cached
			if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) > 24*time.Hour || cached == "" {
				select {
				case slots <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-slots }()
				if fresh := c.fetchPicture(ctx, remote); fresh != nil {
					data = fresh
					if os.MkdirAll(dir, 0o700) == nil {
						if f, err := os.CreateTemp(dir, ".picture-"); err == nil {
							tmp := f.Name()
							_, writeErr := f.Write(data)
							closeErr := f.Close()
							if writeErr == nil && closeErr == nil {
								_ = os.Rename(tmp, path)
							}
							_ = os.Remove(tmp)
						}
					}
				}
			}
			chat.Picture = pictureData(data)
		}(&chats[i], remotes[i])
	}
	wg.Wait()
}

func pictureData(data []byte) string {
	if len(data) == 0 || len(data) > 2<<20 {
		return ""
	}
	// Bound decoded memory before decoding the full stream (including truncation).
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 || int64(cfg.Width)*int64(cfg.Height) > 4<<20 {
		return ""
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return ""
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return ""
}

func (c *Client) fetchPicture(ctx context.Context, raw string) []byte {
	base, err := url.Parse(c.BaseURL)
	if err != nil {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	u = base.ResolveReference(u)
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil
	}
	// Never send the WAHA key to a CDN or through a redirect.
	if strings.EqualFold(u.Host, base.Host) && u.Scheme == base.Scheme {
		req.Header.Set("X-Api-Key", c.APIKey)
	}
	client := *c.HTTP
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || pictureData(data) == "" {
		return nil
	}
	return data
}
