// wsn-record si collega al WebSocket di WAHA e salva ogni evento su file.
// È il pezzo "usa e getta" di CopyaGo #1232, senza GUI: gira anche su un
// server headless.
//
//	WAHA_URL=http://truenas:3000 WAHA_API_KEY=... wsn-record -dir payloads
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"wsn/internal/config"
	"wsn/internal/recorder"
	"wsn/internal/waha"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	dir := flag.String("dir", firstNonEmpty(cfg.RecordDir, "payloads"), "cartella dove salvare gli eventi")
	session := flag.String("session", cfg.Session, "sessione WAHA (* per tutte)")
	events := flag.String("events", "*,engine.event", "eventi separati da virgola (* non include engine.event)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c := waha.New(cfg.BaseURL, cfg.APIKey, *session)
	rec := &recorder.Recorder{Dir: *dir}
	slog.Info("in ascolto", "waha", cfg.BaseURL, "session", *session, "dir", *dir)

	err = c.Listen(ctx, func(ev waha.Event) {
		path, err := rec.Save(ev)
		if err != nil {
			slog.Error("salvataggio fallito", "event", ev.Event, "err", err)
			return
		}
		slog.Info("evento", "event", ev.Event, "file", path)
	}, func(s string) { slog.Info("ws " + s) }, strings.Split(*events, ",")...)
	if err != nil && ctx.Err() == nil {
		slog.Error("uscita", "err", err)
		os.Exit(1)
	}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
