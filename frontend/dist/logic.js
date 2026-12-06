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
    if (!c) c = { id, name: "", picture: "" };
    c.lastMessage = m;
    return {
      chats: [c, ...chats.filter((x) => x.id !== id)],
      chatId: id,
      unread: !m.fromMe && id !== current,
    };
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

  // Le emoticon classiche di MSN e la loro emoji. Si convertono solo nel testo
  // mostrato: il testo inviato resta quello scritto. Scelte per evitare falsi
  // positivi: "8)" da solo non c'è (solo "8-)"), e mancano le lettere che nei
  // testi normali sono elenchi o note: "(a)", "(b)", "(c)", "(d)", "(i)", "(p)", "(*)".
  const EMOTICONS = [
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
    [":'(", "😢"],
    ["8-)", "😎"],
    ["(L)", "❤️"], ["(U)", "💔"],
    ["(Y)", "👍"], ["(N)", "👎"],
    ["(K)", "💋"], ["(F)", "🌹"], ["(W)", "🥀"],
    ["(H)", "😎"], ["(6)", "😈"],
  ];
  const EMOTICON_MAP = new Map(EMOTICONS.map(([k, v]) => [k.toUpperCase(), v]));

  const reEscape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  // Prima i protetti (blocchi e frammenti di codice, indirizzi web): si lasciano
  // com'erano. Poi le emoticon, non attaccate a lettere o cifre ("f(Y)", "10:D").
  const EMOTICON_RE = new RegExp(
    "```[\\s\\S]*?```|`[^`\\n]*`|(?:https?:\\/\\/|www\\.)\\S+|" +
      "(?<![\\p{L}\\p{N}])(" +
      [...EMOTICON_MAP.keys()].sort((a, b) => b.length - a.length).map(reEscape).join("|") +
      ")(?![\\p{L}\\p{N}])",
    "giu"
  );

  // convertEmoticons: il testo con le emoticon sostituite da emoji (solo per mostrarlo).
  function convertEmoticons(text) {
    return String(text || "").replace(EMOTICON_RE, (all, emo) => (emo ? EMOTICON_MAP.get(emo.toUpperCase()) : all));
  }

  // Emoji del picker, nell'ordine di MSN: una per emoticon, senza doppioni.
  const PICKER_EMOJI = [...new Set(EMOTICONS.map(([, e]) => e)), "🎂", "☕", "🍺", "🎁", "🌟"];

  // insertAt: inserisce `ins` nel testo al posto della selezione [start, end);
  // dà il nuovo testo e la posizione del cursore dopo l'inserimento.
  function insertAt(text, start, end, ins) {
    const s = Math.max(0, Math.min(start, text.length));
    const e = Math.max(s, Math.min(end, text.length));
    return { text: text.slice(0, s) + ins + text.slice(e), caret: s + ins.length };
  }

  return { convertEmoticons, EMOTICONS, PICKER_EMOJI, insertAt, isGroup, chatOf, claimMessage, bumpChatList, displayId, splitAccount, accountLabel };
});
