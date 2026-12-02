# wsn messenger

<img src="docs/logo.png" alt="Logo di wsn messenger" width="200">

Un client WhatsApp desktop leggero, con la faccia di MSN Messenger e l'estetica
Frutiger Aero: cielo, vetro, bottoni lucidi, cornice verde attorno all'avatar.

![wsn messenger](docs/screenshot.png)

wsn non parla con WhatsApp direttamente: passa da
[WAHA](https://waha.devlike.pro/) (WhatsApp HTTP API) con il motore **GOWS**,
che fa da dispositivo collegato. wsn è solo un'interfaccia sopra le API di WAHA:
niente WhatsApp Web incorporato, niente centinaia di MB di JavaScript.

Ha anche un secondo scopo: provare sul campo le API di WAHA e registrare i
payload veri, da riusare come fixture in CopyaGo (issue #1232 e #1234).

## Come è fatto

```
 ┌───────────────┐   REST (X-Api-Key)    ┌─────────────┐        ┌──────────┐
 │ wsn (Wails)   │ ────────────────────▶ │ WAHA + GOWS │ ◀────▶ │ WhatsApp │
 │ Go + HTML/CSS │ ◀──── WebSocket /ws ─ │  (Docker)   │        └──────────┘
 └──────┬────────┘       eventi          └─────────────┘
        │ opzionale
        ▼
  payloads/AAAA-MM-GG/*.json   ← ogni evento grezzo, uno per file
```

- **Go** per il backend, **[Wails v2](https://wails.io/)** per la finestra: usa la
  webview del sistema (WebKitGTK su Linux, WebView2 su Windows, WKWebView su
  macOS), non un Chromium incorporato.
- **Frontend senza build**: HTML, CSS e JS puri in `frontend/dist`. Niente npm.
- Gli eventi arrivano dal **WebSocket** di WAHA (`/ws`), non dai webhook: un client
  desktop non deve aprire porte. L'involucro dell'evento è lo stesso dei webhook.

| Percorso | Cosa c'è |
|---|---|
| `main.go`, `app.go` | avvio di Wails e metodi chiamati dal frontend |
| `internal/waha` | client REST e WebSocket per WAHA, con i tipi parziali dei payload |
| `internal/recorder` | salva ogni evento grezzo su file |
| `internal/config` | configurazione da file e variabili d'ambiente |
| `cmd/wsn-record` | registratore di eventi senza GUI, per server headless |
| `frontend/dist` | l'interfaccia MSN |

## Requisiti

- Un'istanza WAHA con motore GOWS raggiungibile, per esempio:

  ```sh
  docker run -d --name waha -p 3000:3000 \
    -e WAHA_DEFAULT_ENGINE=GOWS -e WAHA_API_KEY=cambiami \
    devlikeapro/waha
  ```

  Con WAHA Core gli allegati in arrivo potrebbero non essere scaricabili: è una
  delle cose da verificare (vedi [TODO.md](TODO.md)).
- Go 1.26 o più recente (lo richiedono le dipendenze).
- Per la GUI: la [CLI di Wails](https://wails.io/docs/gettingstarted/installation)
  (`go install github.com/wailsapp/wails/v2/cmd/wails@latest`) e, su Linux, le
  librerie di sviluppo di GTK3 e WebKitGTK (`wails doctor` dice quali mancano).

## Configurazione

File `~/.config/wsn/config.json` (su Windows `%AppData%\wsn\config.json`):

```json
{
  "baseUrl": "http://localhost:3000",
  "apiKey": "cambiami",
  "session": "default",
  "recordDir": "/percorso/payloads"
}
```

Ogni campo si può sovrascrivere con una variabile d'ambiente: `WAHA_URL`,
`WAHA_API_KEY`, `WAHA_SESSION`, `WSN_RECORD_DIR`. Se `recordDir` è vuoto, la GUI
non registra niente.

## Uso

**Client desktop**

```sh
wails dev      # sviluppo, con ricarica del frontend
wails build    # binario in build/bin/
```

Al primo avvio, se la sessione non è collegata, wsn mostra il QR: su WhatsApp
apri *Impostazioni → Dispositivi collegati → Collega un dispositivo*.

**Solo registrazione** (senza GUI, anche via SSH sul server):

```sh
go run ./cmd/wsn-record -dir payloads
# opzioni: -session '*'  -events 'message,message.any,session.status'
```

Di default chiede `*` più `engine.event`, che WAHA esclude da `*`.

> I file registrati contengono numeri, nomi e messaggi veri: sono salvati con
> permessi `0600` e `payloads/` è in `.gitignore`. Vanno ripuliti prima di
> diventare fixture.

## Sviluppo

```sh
go test ./...
go vet ./internal/... ./cmd/...
GOOS=windows go build .   # compila anche la GUI senza cgo né WebKitGTK
```

## Licenza

[GPL-3.0-or-later](LICENSE). wsn non è affiliato a WhatsApp, Meta, Microsoft o
devlike.pro; "MSN Messenger" è citato solo come ispirazione estetica.
