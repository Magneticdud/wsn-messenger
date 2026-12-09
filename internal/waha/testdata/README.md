# Fixture REST di WAHA (sintetiche)

Questi file NON sono registrazioni di un WAHA reale (non ne esistono ancora).
Sono costruiti a mano dagli schemi dell'OpenAPI di WAHA 2026.10.1 e imitano
l'output di `scripts/sanitize_payloads.py`: alias `redacted-NNNNNN` per le
stringhe libere, numeri azzerati, solo valori "sicuri" (`WORKING`, `GOWS`,
`image/png`, ...) lasciati in chiaro.

Quando ci saranno payload veri, passati da `sanitize_payloads.py`, si possono
sostituire questi file mantenendo i nomi: i test confrontano la risposta
decodificata con il JSON della fixture, non con valori scritti nel codice.

Limite: lo script accetta solo oggetti JSON alla radice, quindi per le risposte
che sono array (`chats_overview.json`, `messages.json`) la registrazione andrà
incapsulata/estratta prima di sostituire il file.

`contacts_all.json` (`GET /api/contacts/all`): l'OpenAPI di WAHA non descrive la
risposta di questo endpoint (solo i parametri). La forma (array di oggetti con
`id`, `name`, `pushname` e qualche flag) corrisponde a `toWAContact` di WAHA
(GOWS, NOWEB, WEBJS), letto dal sorgente, non a una risposta registrata da un
WAHA reale.
