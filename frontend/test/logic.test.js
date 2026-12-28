"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { convertEmoticons, emoticonParts, EMOTICONS, SHORTCUTS, PICKER, insertAt, isGroup, chatOf, claimMessage, bumpChatList, pairingChanged, nextMeId, displayId, splitAccount, accountLabel } = require("../dist/logic.js");

const inMsg = (id, from, extra = {}) => ({ id, from, to: "me@c.us", fromMe: false, timestamp: 1, ...extra });
const outMsg = (id, to, extra = {}) => ({ id, from: "me@c.us", to, fromMe: true, timestamp: 1, ...extra });

test("chatOf: messaggio in arrivo -> mittente, nostro -> destinatario", () => {
  assert.equal(chatOf(inMsg("a", "39@c.us")), "39@c.us");
  assert.equal(chatOf(outMsg("b", "40@c.us")), "40@c.us");
  assert.equal(chatOf(inMsg("c", "grp@g.us", { participant: "39@c.us" })), "grp@g.us");
});

test("isGroup riconosce solo @g.us", () => {
  assert.equal(isGroup("1@g.us"), true);
  assert.equal(isGroup("1@c.us"), false);
});

test("claimMessage: lo stesso id arrivato due volte si mostra una sola", () => {
  const seen = new Set();
  assert.equal(claimMessage(seen, inMsg("m1", "39@c.us")), true);
  assert.equal(claimMessage(seen, inMsg("m1", "39@c.us")), false);
  assert.equal(seen.size, 1);
});

test("claimMessage: id diversi con stesso testo e timestamp non sono doppioni", () => {
  const seen = new Set();
  assert.equal(claimMessage(seen, inMsg("m1", "39@c.us", { body: "ciao", timestamp: 5 })), true);
  assert.equal(claimMessage(seen, inMsg("m2", "39@c.us", { body: "ciao", timestamp: 5 })), true);
});

test("claimMessage: senza id si mostra sempre e non si ricorda nulla", () => {
  const seen = new Set();
  assert.equal(claimMessage(seen, { body: "x" }), true);
  assert.equal(claimMessage(seen, { body: "x" }), true);
  assert.equal(claimMessage(seen, { id: "", body: "x" }), true);
  assert.equal(seen.size, 0);
});

test("claimMessage: storico + evento live dello stesso messaggio (invio e message.any)", () => {
  const seen = new Set();
  const history = [inMsg("a", "39@c.us"), outMsg("b", "39@c.us")];
  const shown = history.filter((m) => claimMessage(seen, m));
  assert.equal(shown.length, 2);
  // L'evento live ripete "b" (eco dell'invio): ignorato; "c" è nuovo.
  assert.equal(claimMessage(seen, outMsg("b", "39@c.us")), false);
  assert.equal(claimMessage(seen, inMsg("c", "39@c.us")), true);
});

test("claimMessage: dopo seen.clear() (cambio chat) lo stesso id si rivede", () => {
  const seen = new Set();
  claimMessage(seen, inMsg("m1", "39@c.us"));
  seen.clear();
  assert.equal(claimMessage(seen, inMsg("m1", "39@c.us")), true);
});

test("claimMessage: l'ordine di arrivo è conservato, anche fuori ordine di timestamp", () => {
  const seen = new Set();
  const arrivals = [inMsg("a", "39@c.us", { timestamp: 30 }), inMsg("b", "39@c.us", { timestamp: 10 }),
    inMsg("a", "39@c.us", { timestamp: 30 }), inMsg("c", "39@c.us", { timestamp: 10 })];
  const shown = arrivals.filter((m) => claimMessage(seen, m)).map((m) => m.id);
  assert.deepEqual(shown, ["a", "b", "c"]); // nessun riordino per timestamp
});

test("bumpChatList: la chat del messaggio sale in cima, le altre restano in ordine", () => {
  const chats = [{ id: "1@c.us" }, { id: "2@c.us" }, { id: "3@c.us" }];
  const m = inMsg("m", "3@c.us");
  const r = bumpChatList(chats, m, null);
  assert.deepEqual(r.chats.map((c) => c.id), ["3@c.us", "1@c.us", "2@c.us"]);
  assert.equal(r.chats[0].lastMessage, m);
  assert.equal(r.chats.length, 3);
  assert.equal(r.chatId, "3@c.us");
});

test("bumpChatList: chat già in cima resta unica", () => {
  const r = bumpChatList([{ id: "1@c.us" }, { id: "2@c.us" }], inMsg("m", "1@c.us"), null);
  assert.deepEqual(r.chats.map((c) => c.id), ["1@c.us", "2@c.us"]);
});

test("bumpChatList: chat sconosciuta viene creata in cima", () => {
  const r = bumpChatList([{ id: "1@c.us" }], inMsg("m", "9@c.us"), null);
  assert.deepEqual(r.chats.map((c) => c.id), ["9@c.us", "1@c.us"]);
  assert.equal(r.chats[0].name, "");
  assert.equal(r.chats[0].picture, "");
});

test("bumpChatList: lista vuota", () => {
  const r = bumpChatList([], inMsg("m", "9@c.us"), null);
  assert.equal(r.chats.length, 1);
});

test("bumpChatList: non letta solo se non nostra e chat non aperta", () => {
  const chats = [{ id: "1@c.us" }];
  assert.equal(bumpChatList(chats, inMsg("a", "1@c.us"), "2@c.us").unread, true);
  assert.equal(bumpChatList(chats, inMsg("a", "1@c.us"), "1@c.us").unread, false);
  assert.equal(bumpChatList(chats, outMsg("a", "1@c.us"), "2@c.us").unread, false);
});

test("bumpChatList: messaggio di gruppo usa l'id del gruppo", () => {
  const r = bumpChatList([{ id: "1@c.us" }], inMsg("g", "grp@g.us", { participant: "5@c.us" }), "1@c.us");
  assert.equal(r.chatId, "grp@g.us");
  assert.equal(r.unread, true);
});

test("bumpChatList: due messaggi di fila, vince l'ultimo come anteprima", () => {
  const m1 = inMsg("1", "1@c.us"), m2 = inMsg("2", "2@c.us"), m3 = inMsg("3", "1@c.us");
  let chats = [];
  for (const m of [m1, m2, m3]) chats = bumpChatList(chats, m, null).chats;
  assert.deepEqual(chats.map((c) => c.id), ["1@c.us", "2@c.us"]);
  assert.equal(chats[0].lastMessage, m3);
});

test("displayId: solo i JID di utente diventano numeri con il +", () => {
  assert.equal(displayId("393331234567@c.us"), "+393331234567");
  assert.equal(displayId("393331234567:12@s.whatsapp.net"), "+393331234567");
  assert.equal(displayId("80123456789012@lid"), "Contatto WhatsApp …9012");
  assert.notEqual(displayId("80123456781111@lid"), displayId("80123456782222@lid"));
  assert.equal(displayId("120363000000000000@g.us"), "Gruppo");
  assert.equal(displayId("120363000000000000@newsletter"), "Canale");
});

test("splitAccount separa profilo e sessione al primo /", () => {
  assert.deepEqual(splitAccount("casa/default"), { profile: "casa", session: "default" });
  assert.deepEqual(splitAccount("default"), { profile: "", session: "default" });
});

test("accountLabel mostra il profilo solo se ce n'è più d'uno", () => {
  assert.equal(accountLabel("waha/negozio", 1), "negozio");
  assert.equal(accountLabel("lavoro/negozio", 2), "lavoro › negozio");
});

test("convertEmoticons: emoticon base", () => {
  assert.equal(convertEmoticons("ciao :)"), "ciao 🙂");
  assert.equal(convertEmoticons(":-) :D ;) :( :P"), "🙂 😃 😉 🙁 😛");
  assert.equal(convertEmoticons("(L) e (Y)"), "❤️ e 👍");
  assert.equal(convertEmoticons("bravo (Y)!"), "bravo 👍!");
  assert.equal(convertEmoticons(":'("), "😢");
});

test("convertEmoticons: maiuscole e minuscole come in MSN", () => {
  assert.equal(convertEmoticons("(l) (L) (y) :d :p"), "❤️ ❤️ 👍 😃 😛");
});

test("convertEmoticons: URL non toccati", () => {
  assert.equal(convertEmoticons("vedi http://x/:) e (Y)"), "vedi http://x/:) e 👍");
  assert.equal(convertEmoticons("https://a.it/?q=:D&b=(L)"), "https://a.it/?q=:D&b=(L)");
  assert.equal(convertEmoticons("www.x.it/:)"), "www.x.it/:)");
});

test("convertEmoticons: codice non toccato", () => {
  assert.equal(convertEmoticons("usa `a :) b` ma :)"), "usa `a :) b` ma 🙂");
  assert.equal(convertEmoticons("```\nf(Y) :)\n(L)\n``` (L)"), "```\nf(Y) :)\n(L)\n``` ❤️");
  // un apice solo non apre un frammento di codice
  assert.equal(convertEmoticons("l'altro :) `x"), "l'altro 🙂 `x");
});

test("convertEmoticons: niente falsi positivi nel testo normale", () => {
  for (const t of ["voto 8) ottimo", "(a) uno (b) due", "f(Y)", "ore 10:D", "Re:Pizza", "(c) 2026", "nota (*)", "a(L)b", ":Dopo", "(1)", "nota (6)", "lettera (f) e (h)", "(K) (W) (U) (N)", "8-)"]) {
    assert.equal(convertEmoticons(t), t, t);
  }
});

test("convertEmoticons: vuoto e non stringhe", () => {
  assert.equal(convertEmoticons(""), "");
  assert.equal(convertEmoticons(undefined), "");
});

test("convertEmoticons non modifica il testo di partenza (quello inviato)", () => {
  const sent = "ciao :) (L)";
  convertEmoticons(sent);
  assert.equal(sent, "ciao :) (L)");
});

test("picker: una voce per emoticon, emoji senza doppioni; insertAt inserisce al cursore o sostituisce la selezione", () => {
  assert.equal(PICKER.length, EMOTICONS.length);
  assert.equal(new Set(PICKER.map((p) => p.emoji)).size, PICKER.length);
  assert.deepEqual(insertAt("ab", 1, 1, "🙂"), { text: "a🙂b", caret: 3 });
  assert.deepEqual(insertAt("abc", 1, 3, "x"), { text: "ax", caret: 2 });
  assert.deepEqual(insertAt("ab", 9, 99, "x"), { text: "abx", caret: 3 });
});

test("emoticon MSN: ogni emoji disegna una sola emoticon, ogni file esiste", () => {
  const fs = require("node:fs");
  const path = require("node:path");
  const dir = path.join(__dirname, "../dist/emoticons");
  const seen = new Map();
  for (const e of EMOTICONS) {
    assert.ok(fs.existsSync(path.join(dir, e.file + ".png")), e.file);
    if (e.animated) assert.ok(fs.existsSync(path.join(dir, e.file + "-static.png")), e.file + "-static");
    for (const em of e.emoji) {
      const k = em.replace(/\uFE0F/g, "");
      assert.ok(!seen.has(k), `${em} sia in ${seen.get(k)} sia in ${e.file}`);
      seen.set(k, e.file);
    }
  }
  // ogni scorciatoia diventa un'emoji che ha la sua emoticon
  for (const [k, em] of SHORTCUTS) assert.equal(typeof emoticonParts(em)[0], "object", k);
});

const files = (text) => emoticonParts(text).map((p) => (typeof p === "string" ? p : `[${p.file}]`)).join("");

test("emoticonParts: emoji Unicode disegnate con le emoticon MSN", () => {
  assert.equal(files("ciao 😇 e 😈!"), "ciao [angel] e [devil]!");
  assert.equal(files("😀😃"), "[open-mouthed-smile][open-mouthed-smile]");
  assert.deepEqual(emoticonParts("🎂")[0], { emoji: "🎂", file: "birthday-cake", name: "Torta", animated: true });
});

test("emoticonParts: con e senza selettore di variante", () => {
  assert.equal(files("❤️ ❤ ☀️ ☀"), "[red-heart] [red-heart] [sun] [sun]");
  // l'emoji tiene il suo selettore, così l'alt e la copia sono quelli ricevuti
  assert.equal(emoticonParts("❤️")[0].emoji, "❤️");
});

test("emoticonParts: sequenze più lunghe e emoji senza emoticon restano come sono", () => {
  for (const t of ["👍🏽", "❤️‍🔥", "👨‍👩‍👦", "#️⃣", "🦄", "testo senza emoji", "✋🏻"]) {
    assert.equal(files(t), t, t);
  }
  assert.equal(files("👍🏽👍"), "👍🏽[thumbs-up]");
});

test("emoticonParts: vuoto e non stringhe", () => {
  assert.deepEqual(emoticonParts(""), []);
  assert.deepEqual(emoticonParts(undefined), []);
});

test("pairingChanged: SCAN_QR_CODE azzera sempre, anche senza identità precedente", () => {
  assert.equal(pairingChanged("39@c.us", { status: "SCAN_QR_CODE" }), true);
  assert.equal(pairingChanged("", { status: "SCAN_QR_CODE" }), true);
});

test("pairingChanged: stessa identità o prima identità non azzerano", () => {
  assert.equal(pairingChanged("39@c.us", { status: "WORKING", me: { id: "39@c.us" } }), false);
  assert.equal(pairingChanged("", { status: "WORKING", me: { id: "39@c.us" } }), false);
  assert.equal(pairingChanged("39@c.us", { status: "STARTING" }), false);
  assert.equal(pairingChanged("39@c.us", { status: "WORKING", me: {} }), false);
  assert.equal(pairingChanged("39@c.us", undefined), false);
});

test("pairingChanged: un'altra identità azzera", () => {
  assert.equal(pairingChanged("39@c.us", { status: "WORKING", me: { id: "40@c.us" } }), true);
});

test("nextMeId: ricorda l'identità, la perde durante l'abbinamento, la tiene senza me", () => {
  assert.equal(nextMeId("", { status: "WORKING", me: { id: "39@c.us" } }), "39@c.us");
  assert.equal(nextMeId("39@c.us", { status: "SCAN_QR_CODE" }), "");
  assert.equal(nextMeId("39@c.us", { status: "STARTING" }), "39@c.us");
  assert.equal(nextMeId("39@c.us", { status: "WORKING", me: { id: "40@c.us" } }), "40@c.us");
});

test("riabbinamento: scansione, poi stesso o altro telefono: l'azzeramento scatta una volta e il resto riparte da zero", () => {
  let me = "", resets = 0;
  const see = (s) => { if (pairingChanged(me, s)) resets++; me = nextMeId(me, s); };
  see({ status: "WORKING", me: { id: "A" } });
  see({ status: "SCAN_QR_CODE" });
  see({ status: "WORKING", me: { id: "B" } }); // dopo la scansione me era "": nessun secondo azzeramento
  assert.equal(resets, 1);
  see({ status: "WORKING", me: { id: "C" } }); // cambio di telefono senza passare dalla scansione
  assert.equal(resets, 2);
});

test("bumpChatList: dopo l'azzeramento un messaggio crea una riga senza etichette del vecchio abbinamento", () => {
  const old = [{ id: "391110000001@c.us", name: "Mario Rossi (rubrica A)", picture: "p" }];
  const kept = bumpChatList(old, inMsg("m1", "391110000001@c.us"), null).chats[0];
  assert.equal(kept.name, "Mario Rossi (rubrica A)"); // senza azzeramento l'etichetta resta: per questo si azzera
  const fresh = bumpChatList([], inMsg("m2", "391110000001@c.us"), null).chats[0];
  assert.equal(fresh.name, "");
  assert.equal(fresh.picture, "");
});

test("consenso HTTP solo per IP privati", () => {
  const { needsLANConsent } = require("../dist/logic.js");
  for (const host of ["192.168.10.190", "10.1.2.3", "172.16.0.1", "172.31.255.254", "[fd12::1]", "[::ffff:192.168.1.2]"]) {
    assert.equal(needsLANConsent("http://" + host + ":3000/"), true, host);
  }
  for (const url of ["", "http://192.168.001.001", "http://192.168.1", "http://0xc0.0xa8.1.1", "https://192.168.10.190", "http://localhost", "http://127.0.0.1", "http://172.32.0.1", "http://192.168.0.1.example.org", "http://8.8.8.8", "http://[2001:db8::1]"]) {
    assert.equal(needsLANConsent(url), false, url);
  }
});
