// wsn messenger: un client WhatsApp leggero in stile MSN Messenger,
// che parla con WhatsApp attraverso WAHA (motore GOWS).
package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"

	"wsn/internal/config"
)

//go:embed all:frontend/dist
var assets embed.FS

// Icona della finestra su Linux: Wails la mette nell'eseguibile solo su
// Windows (build/windows/icon.ico) e macOS (da build/appicon.png).
//
//go:embed build/linux/icon.png
var linuxIcon []byte

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config (%s): %v", config.Path(), err)
	}
	app := NewApp(cfg)
	if err := app.loadDevices(); err != nil {
		log.Fatal(err)
	}
	err = wails.Run(&options.App{
		Title:            "wsn messenger",
		Width:            820,
		Height:           620,
		MinWidth:         560,
		MinHeight:        420,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 214, G: 232, B: 248, A: 1},
		OnStartup:        app.startup,
		Bind:             []any{app},
		Linux: &linux.Options{
			Icon:        linuxIcon,
			ProgramName: "wsn",
			// Con Linux nil Wails userebbe Never; impostandolo va ripetuto,
			// altrimenti il valore zero è OnDemand e cambia il rendering.
			WebviewGpuPolicy: linux.WebviewGpuPolicyNever,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
