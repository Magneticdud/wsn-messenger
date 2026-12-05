# TODO

Cosa resta da fare. Le voci **[#1232]** servono anche alla prova di WAHA per
CopyaGo: per ognuna, registrare i payload con `wsn-record` e annotare l'esito.

## Prima di tutto

- [ ] Installare WAHA GOWS sul TrueNAS di sviluppo e collegare il numero di prova.
- [ ] Prima build reale della GUI con `wails build` su una macchina con
      WebKitGTK (qui è stata compilata solo per Windows e mai avviata contro WAHA).
- [ ] Provare contro WAHA vero il selettore di account e il collegamento:
      `GET /api/sessions?all=true`, `POST /api/sessions`, 404 di `start` su una
      sessione inesistente, `auth/request-code`, WebSocket con `session=*`.
- [ ] Verificare contro WAHA vero ogni endpoint usato in `internal/waha`. Sono
      presi dalla documentazione e dall'OpenAPI 2026.10.1, non ancora provati:
      `chats/overview`, `messages`, `sendText`, `sendSeen`, `startTyping`/`stopTyping`,
      `presence`, `auth/qr` con `Accept: application/json`.
- [ ] Confrontare un evento dal WebSocket con lo stesso evento da webhook: hanno
      davvero la stessa forma? Se sì, le fixture registrate valgono per CopyaGo.
- [ ] Capire se arrivano sia `message` sia `message.any` per lo stesso messaggio e
      togliere il doppione dal registratore (`-events` adatti, o filtro).

## Prova di WAHA per CopyaGo [#1232]

- [ ] Chiamata in arrivo: arriva l'evento? Si può rifiutare via API con GOWS? (#1235)
- [ ] Risposta di testo, anche giorni dopo l'ultimo messaggio del cliente.
- [ ] Centinaia di allegati di fila: arrivano tutti, senza buchi?
- [ ] PDF grosso (decine di MB), foto, Word, vocale, video.
- [ ] Messaggio modificato, cancellato, risposta citata, reazione, inoltro.
- [ ] Disconnessione e riconnessione: si recuperano i messaggi arrivati nel frattempo?
- [ ] Contatto con **LID** invece del numero: come arriva, come si risale al numero.
- [ ] Gruppi: come si riconoscono (`@g.us`, `participant`).
- [ ] RAM e CPU del container a riposo e sotto carico.
- [ ] Allegati in arrivo scaricabili con Core ≥ 2026.6.1 (che ora include le
      funzioni di Plus): verificarlo davvero.
- [ ] Script per ripulire i payload dai dati personali (numeri, nomi, testi, media
      in base64) e trasformarli in fixture.
- [ ] Nota per `docs/architettura/05-decisioni.md` di CopyaGo.

## Client: funzioni base mancanti

- [ ] Allegati: anteprima di immagini, download, invio (`sendImage`, `sendFile`, `sendVoice`).
- [ ] Vocali: riproduzione.
- [ ] Nomi dei contatti da rubrica (`/api/contacts/all`) invece che dal solo overview.
- [ ] Foto profilo nella lista contatti, con cache su disco.
- [ ] Nei gruppi, nome del mittente invece del numero.
- [ ] Mostrare risposte citate, reazioni, messaggi modificati e cancellati.
- [ ] Scorrere indietro nella cronologia (paginazione dei messaggi).
- [ ] Notifiche desktop e suono "nuovo messaggio" alla MSN.
- [ ] Icona nella tray e avvio ridotto a icona.
- [ ] Ricerca nei messaggi.
- [ ] Gestire meglio WAHA spento o senza rete: stato chiaro e nuovi tentativi.
- [ ] Schermata di configurazione al primo avvio, invece di dover scrivere il JSON a mano.

## Client: il lato MSN

- [ ] Una finestra per conversazione, come MSN (servono finestre multiple: Wails v3
      le ha, v2 no) oppure conversazioni a schede.
- [ ] Emoticon: picker, e conversione di `:)` `(L)` `(Y)` in emoji.
- [ ] Trillo: scuotere la finestra, e mandarlo come messaggio speciale.
- [ ] "Sta ascoltando:" dal player locale (MPRIS) come messaggio personale.
- [ ] Gruppi della lista contatti (Online / Non in linea / Gruppi), con stato
      vero dalla presenza (`presence.update`, `subscribe`).
- [ ] Toast "X ha effettuato l'accesso" in basso a destra.
- [ ] Temi colore come in MSN 7.5, e font di sistema migliori su Linux.

## Qualità e rilascio

- [ ] Test del client REST con un server finto e i payload registrati.
- [ ] Test del frontend (almeno quelli che servono per i doppioni e l'ordine dei messaggi).
- [ ] Misurare la RAM reale di wsn rispetto a WhatsApp Web e WhatsApp desktop.
- [ ] CI: `go test`, `go vet`, build per Linux, Windows e macOS.
- [ ] Icona dell'app (`build/appicon.png`).
- [ ] Pacchetti: AppImage o Flatpak, e un .exe per Windows.
