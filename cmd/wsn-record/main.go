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
	"path/filepath"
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
	dir := flag.String("dir", "", "cartella dove salvare gli eventi (default: recordDir del config, altrimenti payloads; con più profili una sottocartella per profilo)")
	defProfile, defSession := cfg.SplitAccount(cfg.Session)
	profile := flag.String("profile", defProfile, "profilo del config (server WAHA) da registrare")
	session := flag.String("session", defSession, "sessione WAHA (* per tutte), oppure profilo/sessione")
	events := flag.String("events", "*,engine.event", "eventi separati da virgola (* non include engine.event)")
	flag.Parse()

	// -session accetta anche "profilo/sessione", come session nel config.
	if strings.Contains(*session, "/") {
		p, s := cfg.SplitAccount(*session)
		if explicit("profile") && p != *profile {
			fmt.Fprintf(os.Stderr, "-profile %q e -session %q indicano profili diversi\n", *profile, *session)
			os.Exit(2)
		}
		*profile, *session = p, s
	}
	if *session != "*" && !waha.ValidSessionName(*session) {
		fmt.Fprintf(os.Stderr, "sessione %q non valida: lettere, cifre, - e _, oppure *\n", *session)
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	p := cfg.Profile(*profile)
	if p == nil {
		fmt.Fprintf(os.Stderr, "profilo %q non trovato nel config\n", *profile)
		os.Exit(2)
	}
	if *dir == "" {
		// Come la GUI: con più profili ognuno ha la sua sottocartella, anche
		// in payloads, così i server non si mescolano tra un avvio e l'altro.
		*dir = "payloads"
		if cfg.RecordDir != "" {
			*dir = cfg.RecordDir
		}
		if len(cfg.Profiles) > 1 {
			*dir = filepath.Join(*dir, p.Name)
		}
	}
	c := waha.New(p.BaseURL, p.APIKey, *session)
	rec := &recorder.Recorder{Dir: *dir}
	slog.Info("in ascolto", "profile", p.Name, "waha", p.BaseURL, "session", *session, "dir", *dir)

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

// explicit dice se il flag name è stato passato sulla riga di comando.
func explicit(name string) bool {
	found := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}
