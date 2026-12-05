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

  return { isGroup, chatOf, claimMessage, bumpChatList };
});
