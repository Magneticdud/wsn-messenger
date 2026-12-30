// wsn messenger — logica pura del frontend (doppioni e ordine dei messaggi).
// Nessuna dipendenza dal DOM: nel browser/Wails espone window.WsnLogic
// (si carica con un <script> prima di app.js), in Node si usa con require()
// dai test (frontend/test, `node --test`).
(function (root, factory) {
  const api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.WsnLogic = api;
})(typeof self !== "undefined" ? self : this, function () {
  "use strict";

  const isGroup = (id) => id.endsWith("@g.us");
  const chatOf = (m) => (m.fromMe ? m.to : m.from);

  // claimMessage: true se il messaggio va mostrato (e ne ricorda l'id in `seen`),
  // false se l'id è già stato mostrato. Senza id non si può dedurre nulla: si mostra sempre.
  function claimMessage(seen, m) {
    if (m.id && seen.has(m.id)) return false;
    if (m.id) seen.add(m.id);
    return true;
  }

  // bumpChatList: porta in cima la chat del messaggio `m` (creandola se manca) e ne
  // aggiorna l'anteprima (lastMessage, sull'oggetto chat stesso). Il resto dell'elenco
  // mantiene l'ordine. `unread` è true se la chat va segnata come non letta:
  // messaggio non nostro e chat diversa da quella aperta.
  function bumpChatList(chats, m, current) {
    const id = chatOf(m);
    let c = chats.find((x) => x.id === id);
    const created = !c;
    if (!c) c = { id, name: "", picture: "" };
    c.lastMessage = m;
    return {
      chats: [c, ...chats.filter((x) => x.id !== id)],
      chatId: id,
      created,
      unread: !m.fromMe && id !== current,
    };
  }

  // pairingChanged: la sessione selezionata ha cambiato abbinamento? `prevMeId` è
  // l'identità (me.id) vista l'ultima volta, "" se nessuna; `s` è lo stato di WAHA.
  // True se la sessione chiede un abbinamento (SCAN_QR_CODE: il telefono è stato
  // scollegato) o se è tornata con un'altra identità. In entrambi i casi chat,
  // anteprime e nomi a video sono del telefono di prima e vanno azzerati.
  function pairingChanged(prevMeId, s) {
    if (!s) return false;
    if (s.status === "SCAN_QR_CODE") return true;
    return !!(prevMeId && s.me && s.me.id && s.me.id !== prevMeId);
  }

  // nextMeId: l'identità da ricordare dopo aver visto lo stato `s`. Durante un
  // abbinamento non c'è identità; senza `me` (sessione in avvio) si tiene la vecchia.
  function nextMeId(prevMeId, s) {
    if (s && s.status === "SCAN_QR_CODE") return "";
    return s && s.me && s.me.id ? s.me.id : prevMeId || "";
  }

  // displayId: come mostrare un JID quando non c'è un nome. Solo i JID di
  // utente sono numeri di telefono: un LID (…@lid) è un identificativo anonimo
  // e mostrarlo con il "+" lo farebbe sembrare un numero di un altro paese.
  function displayId(id) {
    const at = id.indexOf("@");
    const user = (at < 0 ? id : id.slice(0, at)).replace(/:.*/, ""); // via il ":N" del dispositivo
    switch (at < 0 ? "" : id.slice(at + 1)) {
      case "c.us":
      case "s.whatsapp.net":
        return "+" + user;
      case "g.us":
        return "Gruppo";
      case "newsletter":
        return "Canale";
      case "lid": // senza numero: le ultime cifre bastano a distinguerli
        return "Contatto WhatsApp …" + user.slice(-4);
      default:
        return user;
    }
  }

  // Un account è "profilo/sessione": profilo = server WAHA con la sua chiave.
  // I nomi non contengono "/", quindi basta il primo.
  function splitAccount(id) {
    const i = id.indexOf("/");
    return i < 0 ? { profile: "", session: id } : { profile: id.slice(0, i), session: id.slice(i + 1) };
  }

  // accountLabel: con un solo profilo il nome del profilo è rumore e si toglie.
  function accountLabel(id, profileCount) {
    const { profile, session } = splitAccount(id);
    return profileCount > 1 && profile ? `${profile} › ${session}` : session;
  }

  // ---------- emoticon MSN ----------

  // Le emoticon originali di Windows Live Messenger (PNG 19x19 in dist/emoticons,
  // da github.com/bernzrdo/msn-emoticons). Ognuna ha le emoji Unicode che la
  // disegnano: la prima è quella che il picker inserisce e che riceve l'altro,
  // le altre sono sinonimi mostrati con la stessa immagine. Le animate sono APNG,
  // con accanto la versione "-static" (per chi riduce le animazioni).
  // [file, nome, emoji, animata]
  const EMOTICONS = [
    ["smile", "Sorriso", ["🙂", "😊", "☺️"]],
    ["open-mouthed-smile", "Sorriso a bocca aperta", ["😃", "😀", "😄"]],
    ["winking-smile", "Occhiolino", ["😉"], true],
    ["surprised-smile", "Sorpreso", ["😮", "😲"]],
    ["smile-with-tongue-out", "Linguaccia", ["😛"]],
    ["hot-smile", "Sorriso figo", ["😎"]],
    ["angry-smile", "Arrabbiato", ["😠", "😡"]],
    ["embarrassed-smile", "Imbarazzato", ["😳"]],
    ["confused-smile", "Confuso", ["😕"]],
    ["sad-smile", "Triste", ["🙁", "☹️"]],
    ["crying-face", "Pianto", ["😢", "😭"], true],
    ["disappointed-smile", "Deluso", ["😐", "😑"]],
    ["devil", "Diavolo", ["😈"]],
    ["angel", "Angelo", ["😇"]],
    ["red-heart", "Cuore", ["❤️", "♥️"]],
    ["broken-heart", "Cuore spezzato", ["💔"]],
    ["messenger", "Messenger", ["👥"]],
    ["cat-face", "Gatto", ["😺", "🐱"]],
    ["dog-face", "Cane", ["🐶"]],
    ["sleeping-half-moon", "Luna", ["🌜", "🌙"]],
    ["star", "Stella", ["⭐", "🌟"]],
    ["filmstrip", "Pellicola", ["🎞️"]],
    ["note", "Nota musicale", ["🎵", "🎶"]],
    ["e-mail", "E-mail", ["✉️", "📧"]],
    ["red-rose", "Rosa", ["🌹"]],
    ["wilted-rose", "Rosa appassita", ["🥀"]],
    ["clock", "Orologio", ["🕑", "⏰"]],
    ["red-lips", "Bacio", ["💋", "👄"]],
    ["gift-with-a-bow", "Regalo", ["🎁"]],
    ["birthday-cake", "Torta", ["🎂"], true],
    ["camera", "Macchina fotografica", ["📷", "📸"]],
    ["light-bulb", "Lampadina", ["💡"]],
    ["coffee-cup", "Caffè", ["☕"]],
    ["telephone-receiver", "Telefono", ["📞"]],
    ["left-hug", "Abbraccio", ["🫂"]],
    ["beer-mug", "Birra", ["🍺", "🍻"]],
    ["martini-glass", "Martini", ["🍸"]],
    ["boy", "Ragazzo", ["👦"]],
    ["girl", "Ragazza", ["👧"]],
    ["thumbs-up", "Pollice su", ["👍"]],
    ["thumbs-down", "Pollice giù", ["👎"]],
    ["vampire-bat", "Pipistrello", ["🦇"], true],
    ["goat", "Capra", ["🐐"]],
    ["sun", "Sole", ["☀️"]],
    ["rainbow", "Arcobaleno", ["🌈"]],
    ["dont-tell-anyone-smile", "Acqua in bocca", ["🤐"]],
    ["baring-teeth-smile", "Denti stretti", ["😬"]],
    ["nerd-smile", "Secchione", ["🤓"]],
    ["sarcastic-smile", "Sarcastico", ["🤨"]],
    ["secret-telling-smile", "Segreto", ["🤫"]],
    ["sick-smile", "Malato", ["🤢"]],
    ["snail", "Lumaca", ["🐌"]],
    ["turtle", "Tartaruga", ["🐢"]],
    ["plate", "Piatto", ["🍽️"]],
    ["bowl", "Ciotola", ["🥣"]],
    ["pizza", "Pizza", ["🍕"]],
    ["soccer-ball", "Pallone", ["⚽"]],
    ["auto", "Auto", ["🚗"]],
    ["airplane", "Aereo", ["✈️"]],
    ["umbrella", "Ombrello", ["☂️", "☔"]],
    ["island-with-a-palm-tree", "Isola", ["🏝️"]],
    ["computer", "Computer", ["🖥️", "💻"]],
    ["mobile-phone", "Cellulare", ["📱"]],
    ["storm-cloud", "Pioggia", ["🌧️"]],
    ["high-five", "Batti cinque", ["✋"]],
    ["money", "Soldi", ["💰", "🪙"]],
    ["black-sheep", "Pecora nera", ["🐑"]],
    ["i-dont-know-smile", "Boh", ["🤷"], true],
    ["thinking-smile", "Pensieroso", ["🤔"], true],
    ["lightning", "Fulmine", ["⚡", "🌩️"], true],
    ["party-smile", "Festa", ["🥳"], true],
    ["eye-rolling-smile", "Occhi al cielo", ["🙄"], true],
    ["sleepy-smile", "Sonno", ["😴", "🥱"], true],
    ["bunny", "Coniglio", ["🐰"]],
    ["unused-headphones", "Cuffie", ["🎧"]],
    ["unused-fingers-crossed", "Dita incrociate", ["🤞"]],
    ["unused-xbox", "Videogioco", ["🎮"]],
  ].map(([file, name, emoji, animated = false]) => ({ file, name, emoji, animated }));

  // Le scorciatoie scritte a mano che diventano emoji. Solo quelle che si usano
  // ancora fuori da MSN: le altre ("(6)", "(F)", "(H)"...) nei messaggi di
  // WhatsApp sono quasi sempre note o elenchi, non emoticon. Le altre emoticon
  // si scelgono dal picker.
  const SHORTCUTS = [
    [":)", "🙂"], [":-)", "🙂"],
    [":D", "😃"], [":-D", "😃"],
    [":(", "🙁"], [":-(", "🙁"],
    [";)", "😉"], [";-)", "😉"],
    [":P", "😛"], [":-P", "😛"],
    [":O", "😮"], [":-O", "😮"],
    [":|", "😐"], [":-|", "😐"],
    [":S", "😕"], [":-S", "😕"],
    [":$", "😳"], [":-$", "😳"],
    [":@", "😠"], [":-@", "😠"],
    [":'(", "😢"], [":'-(", "😢"],
    ["(L)", "❤️"], ["(Y)", "👍"],
  ];
  const SHORTCUT_MAP = new Map(SHORTCUTS.map(([k, v]) => [k.toUpperCase(), v]));

  const reEscape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  // Prima i protetti (blocchi e frammenti di codice, indirizzi web): si lasciano
  // com'erano. Poi le scorciatoie, non attaccate a lettere o cifre ("f(Y)", "10:D").
  const SHORTCUT_RE = new RegExp(
    "```[\\s\\S]*?```|`[^`\\n]*`|(?:https?:\\/\\/|www\\.)\\S+|" +
      "(?<![\\p{L}\\p{N}])(" +
      [...SHORTCUT_MAP.keys()].sort((a, b) => b.length - a.length).map(reEscape).join("|") +
      ")(?![\\p{L}\\p{N}])",
    "giu"
  );

  // convertEmoticons: il testo con le scorciatoie sostituite da emoji (solo per mostrarlo).
  function convertEmoticons(text) {
    return String(text || "").replace(SHORTCUT_RE, (all, emo) => (emo ? SHORTCUT_MAP.get(emo.toUpperCase()) : all));
  }

  // Emoji -> emoticon. Il selettore di variante U+FE0F è facoltativo: "❤" e "❤️"
  // sono lo stesso cuore.
  const noVS = (s) => s.replace(/\uFE0F/g, "");
  const BY_EMOJI = new Map();
  for (const e of EMOTICONS) for (const em of e.emoji) BY_EMOJI.set(noVS(em), e);
  // Un'emoji fa parte di una sequenza più lunga (tono della pelle, ZWJ come
  // "❤️‍🔥", tasto "#️⃣") se le sta attaccato uno di questi: allora resta emoji.
  const EMOJI_RE = new RegExp(
    "(?<!\\u200D)(" +
      [...BY_EMOJI.keys()].sort((a, b) => b.length - a.length).map(reEscape).join("|") +
      ")\\uFE0F?(?![\\uFE0F\\u200D\\u20E3\\u{1F3FB}-\\u{1F3FF}])",
    "gu"
  );

  // emoticonParts: il testo diviso in pezzi: stringhe e, al posto di ogni
  // emoji che ha un'emoticon MSN, { emoji, file, name, animated }.
  function emoticonParts(text) {
    const s = String(text || "");
    const out = [];
    let last = 0;
    for (const m of s.matchAll(EMOJI_RE)) {
      if (m.index > last) out.push(s.slice(last, m.index));
      const e = BY_EMOJI.get(m[1]);
      out.push({ emoji: m[0], file: e.file, name: e.name, animated: e.animated });
      last = m.index + m[0].length;
    }
    if (last < s.length) out.push(s.slice(last));
    return out;
  }

  // Il picker: un'emoticon per voce, nell'ordine di MSN; inserisce la prima emoji.
  const PICKER = EMOTICONS.map((e) => ({ emoji: e.emoji[0], file: e.file, name: e.name, animated: e.animated }));

  // insertAt: inserisce `ins` nel testo al posto della selezione [start, end);
  // dà il nuovo testo e la posizione del cursore dopo l'inserimento.
  function insertAt(text, start, end, ins) {
    const s = Math.max(0, Math.min(start, text.length));
    const e = Math.max(s, Math.min(end, text.length));
    return { text: text.slice(0, s) + ins + text.slice(e), caret: s + ins.length };
  }

  // Solo per la visibilità del consenso. Go verifica nuovamente l'IP prima del POST.
  function needsLANConsent(value) {
    let url;
    try { url = new URL(value); } catch { return false; }
    if (url.protocol !== "http:" || url.username || url.password) return false;
    const host = url.hostname;
    // URL espande anche IPv4 abbreviati, ottali ed esadecimali che Go rifiuta.
    if (!host.startsWith("[") && /^http:\/\/([^:/?#]+)/i.exec(value.trim())?.[1] !== host) return false;
    if (/^\[f[cd][0-9a-f]{2}:/.test(host)) return true;
    const mapped = host.match(/^\[::ffff:([0-9a-f]+):[0-9a-f]+\]$/);
    if (!mapped && !/^\d+\.\d+\.\d+\.\d+$/.test(host)) return false;
    const prefix = mapped ? parseInt(mapped[1], 16) : null;
    const [a, b] = mapped ? [prefix >> 8, prefix & 255] : host.split(".").map(Number);
    return a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168);
  }

  return { needsLANConsent, convertEmoticons, emoticonParts, EMOTICONS, SHORTCUTS, PICKER, insertAt, isGroup, chatOf, claimMessage, bumpChatList, pairingChanged, nextMeId, displayId, splitAccount, accountLabel };
});
