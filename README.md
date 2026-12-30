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

  Serve WAHA **2026.6.1 o più recente**: da quella versione la Core gratuita ha
  tutte le funzioni che erano di Plus, comprese le sessioni multiple. Montare un
  volume su `/app/.sessions` per non dover ricollegare i telefoni a ogni riavvio.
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

`session` è l'account da aprire al primo avvio. Poi wsn si ricorda l'ultimo
account scelto nel menu e lo salva in `state.json`, accanto a `config.json`, che
invece non viene mai riscritto. `WAHA_SESSION`, se impostata, vince su entrambi.
Se l'account non esiste sul server, wsn apre il primo collegato.

### Più server: personale e lavoro separati

La chiave `WAHA_API_KEY` è la chiave **di amministratore di tutto il server**:
chi ce l'ha vede, legge e comanda *tutte* le sessioni, non solo la sua. Nascondere
un account nel client non protegge niente. Per tenere separati account personali
e di lavoro servono **due istanze WAHA**, ognuna con la sua chiave e il suo volume,
e in wsn un profilo per ciascuna:

```json
{
  "session": "casa/default",
  "profiles": [
    { "name": "casa",   "baseUrl": "http://127.0.0.1:3001",  "apiKey": "chiave-di-casa" },
    { "name": "lavoro", "baseUrl": "https://waha.ditta.it",  "apiKey": "chiave-di-lavoro" }
  ]
}
```

- Il nome del profilo ha lettere, cifre, `-` e `_`. Un account è
  `profilo/sessione`. `session` e `WAHA_SESSION` accettano anche il solo nome
  della sessione, che vale sul primo profilo; un profilo che non esiste è un errore.
- Con `profiles`, `baseUrl` e `apiKey` in cima al file (e `WAHA_URL`,
  `WAHA_API_KEY`) non sono ammessi: wsn si ferma invece di indovinare a quale
  server vadano.
- Il menu *Account* raggruppa gli account per server. Gli eventi arrivano da tutti i
  server insieme; se uno non risponde, gli altri continuano a funzionare e nel menu
  il suo gruppo dice *server non raggiungibile*. Ogni server si interroga per conto
  suo: uno lento non fa aspettare gli account degli altri.
- Il testo non inviato resta con la sua chat e il suo account: cambiando chat o
  account il campo si svuota e lo si ritrova tornando lì. Anche un invio fallito
  torna nella sua chat, mai in quella aperta nel frattempo.
- Con `recordDir` e più profili, ogni profilo registra in `recordDir/<profilo>`.
- Un file senza `profiles` funziona come prima: diventa un solo profilo, `waha`.

Le chiavi restano in chiaro in `config.json`: tienilo con permessi `0600`.

### Chiavi limitate a una sessione

WAHA supporta [chiavi per sessione dalla versione 2026.1](https://waha.devlike.pro/blog/waha-2026-1/).
Per ogni dispositivo crea una chiave distinta con la chiave admin e metti
solo il valore di `key` restituito nel campo `apiKey` del profilo.
Conserva l’ID per identificare la chiave nella dashboard. Sia la risposta
di creazione sia l’elenco `GET /api/keys` possono contenere segreti.

```sh
curl -X POST http://127.0.0.1:3001/api/keys -H "X-Api-Key: $ADMIN_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"isAdmin":false,"session":"default","isActive":true,"actions":{"read":true,"send":true,"control":true,"setting":false,"app":false,"delete":false}}'
```

Verificato su WAHA Core 2026.11.1 con NOWEB (#51). Con due sessioni,
la chiave elenca solo la propria, può avviarla e riceve il suo evento
di stato sul WebSocket con `session=*`. WAHA rifiuta la lettura dell’altra
sessione e dell’elenco delle chiavi. Il test non abbina telefoni.

Per ripetere la prova usa **solo un server vuoto usa e getta**. Imposta
`WSN_TEST_DISPOSABLE_WAHA` all’URL del server e `WSN_TEST_ADMIN` alla sua
chiave admin, poi esegui `go test ./internal/waha -run TestDisposableWAHAKeys -count=1 -v`.
Il test crea e avvia le sessioni `one` e `two` ed emette una chiave.
Elimina il container e i dati temporanei dopo la prova.

Apri **Account → Chiavi…** oppure **Gestisci chiavi…** nella finestra di
accesso. Indica un nome di profilo nuovo, il server WAHA, una sessione già
esistente e la chiave admin. WSN usa la chiave admin una volta sola senza
salvarla e apre subito il nuovo account. Usa HTTPS. HTTP è ammesso su
localhost e loopback. Per gli IP privati (IPv4 RFC 1918 e IPv6 ULA) puoi
accettare esplicitamente HTTP in **Gestisci chiavi**. Il consenso è salvato
solo per quel profilo in `devices.json`. Per HTTP su localhost, loopback e IP
privati, le richieste e il WebSocket ignorano `HTTP_PROXY` e si collegano
direttamente al server. Chi intercetta il traffico può leggere
anche la chiave admin e i messaggi. Per nomi di rete e IP pubblici serve HTTPS.
**Scollega** rimuove solo il profilo locale.
Il profilo automatico `waha` su localhost resta attivo solo in assenza di
profili dispositivo e torna quando scolleghi l’ultimo. I profili configurati
esplicitamente restano attivi anche se puntano a localhost.

Accanto a `config.json`, `devices.json` contiene le chiavi dedicate **in
chiaro** (permessi 0600 su Unix) e i relativi ID. Non condividerlo.
La rimozione locale restituisce l’ID per la revoca nella dashboard WAHA.
Anche se il salvataggio fallisce dopo l’emissione, revoca la chiave indicata
nell’errore. Se manca l’ID perché la risposta non è arrivata, controlla
le chiavi attive della sessione prima di riprovare. Revoca solo la chiave
che hai identificato come indesiderata.

Il sistema operativo rilascia il blocco di scrittura alla chiusura del
processo, anche dopo un arresto anomalo. Lascia al suo posto `devices.json.lck`.
Se due profili hanno lo stesso nome (anche con maiuscole diverse), WSN
mantiene attivo il profilo statico, sospende quello in `devices.json`
e ignora l’ultimo account ricordato con quel nome. **Gestisci chiavi** mostra
il profilo sospeso e il suo ID pubblico. Per riattivare il
dispositivo, rinomina il profilo statico e aggiorna gli eventuali riferimenti
in `config.json` o `WAHA_SESSION`, poi riavvia WSN.

Una chiave limitata protegge da chi ha *solo la chiave*, non da chi controlla
la macchina o il volume di WAHA: chi ha i file della sessione ne ha una copia.
Per separare davvero personale e lavoro servono due server su macchine diverse.

### La chiave sul WebSocket

Sul WebSocket degli eventi WAHA accetta la chiave **solo nella query**
(`/ws?x-api-key=...`): l'header `X-Api-Key` lì viene ignorato. WAHA la toglie dai
propri log, ma un reverse proxy davanti a WAHA può scriverla nei suoi: escludi
`/ws` dai log di accesso, oppure usa una chiave limitata. wsn non la mostra in
errori, log o barra di stato.

## Uso

**Client desktop**

```sh
wails dev      # sviluppo, con ricarica del frontend
wails build    # binario in build/bin/
```

**Installazione su Linux.** Lo zip della release contiene, oltre a `wsn`, la
voce di menu `wsn.desktop` e l'icona `wsn.png`. Per installarli per il solo
utente corrente:

```sh
install -Dm755 wsn ~/.local/bin/wsn
install -Dm644 wsn.png ~/.local/share/icons/hicolor/256x256/apps/wsn.png
mkdir -p ~/.local/share/applications
sed "s|^Exec=wsn$|Exec=$HOME/.local/bin/wsn|" wsn.desktop \
  > ~/.local/share/applications/wsn.desktop
```

Il `sed` scrive nella voce di menu il percorso completo dell'eseguibile appena
installato: così funziona anche se `~/.local/bin` non è nel `PATH` e non avvia
per errore un altro `wsn`.

**Account.** Ogni account è una sessione WAHA, una per numero di telefono, sul
server del suo profilo. Si sceglie dal menu *Account* in cima
alla lista contatti, che segna lo stato di ogni account (🟢 collegato,
🔗 da collegare, ⚪ fermo, 🔴 in errore) e i messaggi arrivati sugli altri.
*➕ Nuovo account…* crea e avvia una sessione nuova: il nome può contenere
lettere senza accenti, cifre, `-` e `_`.

I nomi vengono applicati solo se la generazione della rubrica è ancora corrente,
anche dopo una risoluzione LID in volo; se cambia, tutta la lista mantiene
i nomi dell’overview. Nessun mutex resta occupato durante richieste di rete.
La cache della rubrica verifica `me.id` prima di ogni uso: un cambio di telefono
scarta i nomi precedenti e le letture ancora in volo. Se l’identità non è
verificabile, restano solo i nomi dell’overview. Ogni verifica ha un limite di
250 ms; dopo un fallimento si saltano i nomi della rubrica per 5 secondi per
quella sessione. La verifica dopo la lettura usa un timeout distinto, così un
timeout dei contatti conserva il ripiego verificato e la pausa prima del retry.
La lettura riserva 250 ms della deadline del chiamante alla verifica finale;
un cambio temporaneo di telefono invalida anche le altre letture in volo.
Dopo una risoluzione LID si ricontrolla il telefono prima di applicare i nomi.
Se manca il budget per leggere i contatti, il refresh successivo può riprovare
subito, senza memorizzare un fallimento temporaneo.

**Nomi dei contatti.** In lista il nome è quello della rubrica (una lettura in
blocco di `GET /api/contacts/all`, tenuta in cache per 5 minuti per account); se
manca si usa il nome dell'overview, poi il nome che il contatto si è dato
(pushname), poi il numero. I contatti con un LID si cercano dopo averli tradotti
in numero. Se WAHA non risponde si tiene l'ultima rubrica letta, o i nomi
dell'overview. Nei gruppi, sopra ogni messaggio ricevuto, il mittente prende il
nome dalla stessa rubrica (nome salvato, poi pushname, poi il numero), sia nella
cronologia sia nei messaggi in arrivo. Il formato della risposta di quell'endpoint non è descritto
dall'OpenAPI: i campi `id`, `name` e `pushname` corrispondono a `toWAContact` di
WAHA (GOWS, NOWEB, WEBJS), letto dal sorgente, ma non a una risposta registrata
da un WAHA reale.

**Emoticon.** Le emoji si vedono con le emoticon originali di Windows Live
Messenger (`frontend/dist/emoticons`, da
[bernzrdo/msn-emoticons](https://github.com/bernzrdo/msn-emoticons); le immagini
sono di Microsoft). Un 😇 o un 👍 mandato da WhatsApp si vede come in MSN; le emoji
senza un'emoticon MSN, e quelle con tono della pelle o in sequenza (❤️‍🔥),
restano emoji. Anche poche scorciatoie scritte a mano si vedono come emoticon:
`:)`, `:D`, `;)`, `:P`, `:(`, `:O`, `:|`, `:S`, `:$`, `:@`, `:'(` (anche con il
naso `-`), `(L)` e `(Y)`, in maiuscolo o minuscolo. Non si convertono dentro gli
indirizzi web, dentro il codice (tra apici inversi) né attaccate a lettere o cifre.
Tutto questo vale solo a schermo: il testo inviato resta come scritto, e copiando
dalla conversazione si ottengono le emoji. Il bottone con la faccina sopra il campo
di testo apre il picker: l'emoticon scelta entra nel messaggio come emoji, che
l'altro vede normalmente. Le emoticon animate restano ferme se il sistema chiede
meno animazioni.
Per provare l'interfaccia senza WAHA né Wails:
`python3 -m http.server 8080 --directory frontend` e aprire
`http://localhost:8080/dev/preview.html#apri,picker` (finti dati, solo sviluppo).

**Connessione.** Se WAHA è spento o manca la rete, la barra di stato segnala
la disconnessione e il client riprova automaticamente con attese crescenti
da 1 a 30 secondi. Anche gli elenchi account che non rispondono vengono
richiesti di nuovo; non occorre riavviare l’app. La riconnessione aggiorna
lo stato dell’account senza reinviare messaggi. Gli errori delle operazioni,
compresi gli invii falliti, restano visibili accanto all’avviso di connessione.

**Collegare un telefono.** Quando l'account non è collegato si apre la finestra
di accesso. Se la sessione è ferma, o non esiste ancora sul server, c'è il bottone
per avviarla o crearla. Poi ci sono due modi:

- *Codice QR*: su WhatsApp *Impostazioni → Dispositivi collegati → Collega un
  dispositivo* e inquadra il QR, che si aggiorna da solo.
- *Numero di telefono*: scrivi il numero con il prefisso e premi *Ottieni codice*;
  sul telefono scegli *Collega con il numero di telefono* e digita il codice.

Chiusa la finestra, si riapre cliccando la barra di stato in basso.

**Solo registrazione** (senza GUI, anche via SSH sul server):

```sh
go run ./cmd/wsn-record -dir payloads
# Il registratore conserva una sola copia della coppia message/message.any
# con stessa sessione e payload, con payload.id stringa non vuota
# (finestra di un minuto, ultimi 1024 messaggi).
# Altri eventi e payload diversi rimangono distinti.
# opzioni: -profile lavoro  -session '*'  -events 'message,message.any,session.status'
```

Con `-session '*'` registra gli eventi di tutti gli account. `-session` accetta
anche `profilo/sessione`. Senza `-dir` usa `recordDir` del config (con più profili
`recordDir/<profilo>`, come la GUI), altrimenti `payloads`.

Di default chiede `*` più `engine.event`, che WAHA esclude da `*`.

> I file registrati contengono numeri, nomi e messaggi veri: sono salvati con
> permessi `0600` e `payloads/` è in `.gitignore`. Vanno ripuliti prima di
> diventare fixture.

**Trasformare le registrazioni in fixture** (Python 3.9+, senza dipendenze):

```sh
python3 scripts/sanitize_payloads.py payloads /tmp/wsn-fixtures
# oppure un solo file JSON; la directory di destinazione deve essere nuova
```

Lo script cerca ricorsivamente i `.json`, senza modificare gli originali, e
scrive `fixture-0001.json`, `fixture-0002.json`, ecc. Non copia nomi di file,
date o percorsi delle registrazioni. La destinazione deve essere fuori dalla
directory sorgente; file non validi interrompono la conversione prima di
pubblicare il lotto. Gli errori non riportano frammenti di payload o percorsi.
La sorgente e tutto il suo albero devono essere privi di link simbolici:
anche una sottodirectory simbolica interrompe il lotto, senza produrre fixture.
Anche gli errori di accesso durante la scansione (per esempio una sottodirectory
non leggibile) interrompono il lotto: non vengono saltate registrazioni in silenzio.

La pulizia è ricorsiva anche dentro `_data`, messaggi citati, contatti e array:

- stringhe non vuote diventano alias sintetici `redacted-000001`; stringhe
  identiche nello stesso lotto condividono l'alias, senza salvare una mappa;
- rimangono soltanto i valori di protocollo elencati in `SAFE_STRINGS`
  (per esempio evento `message` e motore `GOWS`), nei rispettivi campi;
- base64 e miniature riconosciute diventano i byte sintetici `fixture` in
  base64; anche stringhe media in campi sconosciuti vengono sostituite;
- numeri diventano zero, inclusi telefoni, timestamp, coordinate e byte;
  booleani, `null`, stringhe vuote, array e oggetti mantengono la loro forma;
- le chiavi elencate in `SCHEMA_KEYS` restano; le altre diventano alias,
  perché anche le chiavi di mappe possono contenere nomi o identificativi.

Controllare le fixture prima di versionarle. Questa scelta conservativa
conserva struttura e uguaglianze esatte, ma non il formato di JID/ID, i valori
di ack, i tempi o media decodificabili come immagini: per test che li richiedono
inserire valori **inventati** nelle fixture generate. Per nuovi campi di schema
si può ampliare `SCHEMA_KEYS` dopo aver verificato che siano nomi fissi di
protocollo. Non aggiungere dati personali alle liste consentite. L'ordine dei
file e le uguaglianze possono comunque rivelare relazioni: la pulizia non
costituisce una garanzia di anonimato per qualsiasi payload arbitrario.

Per la prova CopyaGo, annotare separatamente motore/versione, scenario ed
esito osservato, collegandoli al nome della fixture ripulita. I test inclusi
usano solo dati sintetici e non attestano una prova su un'istanza WAHA reale.

## Sviluppo

```sh
go test ./...
go vet ./internal/... ./cmd/...
GOOS=windows go build .   # compila anche la GUI senza cgo né WebKitGTK
python3 -m unittest discover -s scripts/tests -v
node --test frontend/test/*.test.js   # logica del frontend (frontend/dist/logic.js), Node 20+ senza npm
```

La CI (`.github/workflows/ci.yml`, a ogni push su `main` e a ogni pull request)
esegue `gofmt`, `go vet`, `go test`, i test Python e i test Node del frontend, e
compila per Windows da Linux (`GOOS=windows go build`). Le build complete con
`wails build -s` su Linux, Windows e macOS stanno in `.github/workflows/release.yml`:
partono dopo gli stessi controlli della CI a ogni tag `v*`, che pubblica una release con i tre zip, oppure a mano da
Actions → Release → Run workflow. Su Linux usa Ubuntu 24.04 con `-tags webkit2_41`
(WebKitGTK 4.1); in locale, se hai solo la 4.1, aggiungi lo stesso tag.

## Licenza

[GPL-3.0-or-later](LICENSE). wsn non è affiliato a WhatsApp, Meta, Microsoft o
devlike.pro; "MSN Messenger" è citato solo come ispirazione estetica.

La ricerca nella conversazione filtra il testo di tutti i messaggi caricati, incluse
le pagine precedenti e i nuovi arrivi, senza distinguere maiuscole e minuscole. Non interroga lo
storico sul server. Il contatore indica i risultati; Escape azzera il filtro e
torna alla composizione. Cambiando chat o account la ricerca si azzera.

La lista contatti distingue Online, Non in linea e Gruppi. La presenza viene osservata tramite WAHA `presence/subscribe` e aggiornata con `presence.update`; senza uno stato disponibile i contatti appaiono non in linea. Gli stati vengono azzerati cambiando account o abbinamento.

La conversazione carica inizialmente 50 messaggi. Scorrendo in cima vengono
caricate pagine precedenti di 50 messaggi, mantenendo la posizione di lettura
e ignorando i duplicati. La ricerca locale comprende tutta la cronologia caricata.

Le foto nella lista contatti e nell'intestazione della chat vengono dalle chat
recenti di WAHA. Le immagini sono conservate per 24 ore nella cartella cache
utente `wsn/pictures` (su Linux, `$XDG_CACHE_HOME/wsn/pictures` oppure
`~/.cache/wsn/pictures`); si può cancellarla a programma chiuso. La cache è
separata per server, sessione, account WhatsApp verificato, contatto e URL.
Un errore di rete conserva la foto già salvata; foto mancanti, non valide o
non accessibili mostrano l'icona del contatto o del gruppo. Il caricamento ha
un limite complessivo di cinque secondi e quattro download contemporanei,
con immagini decodificabili di massimo 2 MiB e 4 megapixel (lato massimo
4096 pixel). Le foto salvate restano disponibili anche quando i download sono
occupati; le nuove chat ricevute dal vivo aggiornano nome e foto. Le chiavi WAHA vengono inviate solo al server
configurato e i redirect delle immagini non vengono seguiti.
