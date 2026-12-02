// wsn messenger — frontend senza build: JS puro sopra i binding di Wails.
// window.go.main.App.* sono i metodi di app.go; window.runtime è il runtime Wails.
"use strict";

const api = window.go.main.App;
const $ = (id) => document.getElementById(id);

const state = {
  chats: [],        // ChatSummary da WAHA
  current: null,    // chatId aperta
  seen: new Set(),  // id dei messaggi già mostrati (anti-doppioni)
  unread: new Set(),
  typingTimer: null,
  typingOn: false,
};

// ---------- utilità ----------

const isGroup = (id) => id.endsWith("@g.us");
const chatOf = (m) => (m.fromMe ? m.to : m.from);
const phone = (id) => id.replace(/@.*/, "");

function nameOf(chatId) {
  const c = state.chats.find((c) => c.id === chatId);
  return (c && c.name) || "+" + phone(chatId);
}

function fmtTime(sec) {
  return new Date(sec * 1000).toLocaleTimeString("it-IT", { hour: "2-digit", minute: "2-digit" });
}

function preview(m) {
  if (!m) return "";
  if (m.hasMedia && !m.body) return "📎 allegato";
  return (m.fromMe ? "Tu: " : "") + (m.body || "");
}

function setStatus(text) { $("statusbar").textContent = text; }
function fail(where, err) { console.error(where, err); setStatus("⚠ " + where + ": " + err); }

// ---------- lista contatti ----------

function renderChats() {
  const q = $("search").value.trim().toLowerCase();
  const ul = $("chats");
  ul.replaceChildren();
  const list = state.chats.filter((c) => !q || (c.name || c.id).toLowerCase().includes(q));
  $("chat-count").textContent = `(${list.length})`;
  for (const c of list) {
    const li = document.createElement("li");
    li.dataset.id = c.id;
    li.classList.toggle("active", c.id === state.current);
    li.classList.toggle("unread", state.unread.has(c.id));
    const dot = document.createElement("span");
    dot.className = "dot" + (isGroup(c.id) ? " group" : "");
    const who = document.createElement("div");
    who.className = "who";
    const name = document.createElement("div");
    name.className = "name";
    name.textContent = c.name || "+" + phone(c.id);
    const last = document.createElement("div");
    last.className = "last";
    last.textContent = preview(c.lastMessage);
    who.append(name, last);
    li.append(dot, who);
    li.addEventListener("dblclick", () => openChat(c.id));
    li.addEventListener("click", () => openChat(c.id));
    ul.append(li);
  }
}

async function loadChats() {
  try {
    state.chats = (await api.Chats(100)) || [];
    renderChats();
  } catch (e) { fail("chat", e); }
}

// Porta in cima la chat e aggiorna l'anteprima quando arriva un messaggio.
function bumpChat(m) {
  const id = chatOf(m);
  let c = state.chats.find((c) => c.id === id);
  if (!c) { c = { id, name: "", picture: "" }; }
  c.lastMessage = m;
  state.chats = [c, ...state.chats.filter((x) => x.id !== id)];
  if (!m.fromMe && id !== state.current) state.unread.add(id);
  renderChats();
}

// ---------- conversazione ----------

function appendMsg(m) {
  if (m.id && state.seen.has(m.id)) return;
  if (m.id) state.seen.add(m.id);
  const log = $("log");
  const stick = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  const div = document.createElement("div");
  div.className = "msg" + (m.fromMe ? " mine" : "");
  const hdr = document.createElement("div");
  hdr.className = "hdr";
  const who = document.createElement("b");
  who.textContent = m.fromMe ? "Tu" : (isGroup(state.current) && m.participant ? "+" + phone(m.participant) : nameOf(state.current));
  hdr.append(who, " dice (" + fmtTime(m.timestamp) + "):");
  if (m.fromMe && m.ackName) {
    const ack = document.createElement("span");
    ack.className = "ack";
    ack.dataset.ack = m.id;
    ack.textContent = m.ackName.toLowerCase();
    hdr.append(ack);
  }
  const body = document.createElement("div");
  body.className = "body";
  if (m.hasMedia) {
    const media = document.createElement("span");
    media.className = "media";
    media.textContent = "📎 allegato" + (m.body ? " — " : "");
    body.append(media);
  }
  body.append(m.body || "");
  div.append(hdr, body);
  log.append(div);
  if (stick || m.fromMe) log.scrollTop = log.scrollHeight;
}

async function openChat(id) {
  state.current = id;
  state.unread.delete(id);
  state.seen.clear();
  const c = state.chats.find((c) => c.id === id) || {};
  for (const el of ["convo-head", "log", "compose"]) $(el).classList.remove("hidden");
  $("empty").classList.add("hidden");
  $("typing").classList.add("hidden");
  $("peer-name").textContent = nameOf(id);
  $("peer-sub").textContent = isGroup(id) ? "Gruppo" : "+" + phone(id);
  $("peer-pic").src = c.picture || "";
  $("peer-pic").classList.toggle("hidden", !c.picture);
  $("log").replaceChildren();
  renderChats();
  $("text").focus();
  try {
    const msgs = (await api.Messages(id, 50)) || [];
    if (state.current !== id) return;
    for (const m of msgs) appendMsg(m);
    $("log").scrollTop = $("log").scrollHeight;
    api.MarkSeen(id).catch((e) => console.warn("sendSeen", e));
  } catch (e) { fail("messaggi", e); }
}

async function send(ev) {
  ev.preventDefault();
  const ta = $("text");
  const text = ta.value.trim();
  if (!text || !state.current) return;
  ta.value = "";
  stopTyping();
  try {
    const m = await api.SendText(state.current, text);
    if (m && m.id) { appendMsg(m); bumpChat(m); }
  } catch (e) {
    ta.value = text;
    fail("invio", e);
  }
}

// "sta scrivendo..." verso l'altro: acceso alla prima battuta, spento dopo 4 s di pausa.
function onKey() {
  if (!state.current) return;
  if (!state.typingOn) {
    state.typingOn = true;
    api.Typing(state.current, true).catch(() => {});
  }
  clearTimeout(state.typingTimer);
  state.typingTimer = setTimeout(stopTyping, 4000);
}
function stopTyping() {
  clearTimeout(state.typingTimer);
  if (state.typingOn && state.current) api.Typing(state.current, false).catch(() => {});
  state.typingOn = false;
}

// ---------- sessione e abbinamento ----------

let qrTimer = null;

async function refreshSession() {
  let s;
  try { s = await api.Status(); } catch (e) { fail("WAHA non raggiungibile", e); showPair("WAHA non raggiungibile: " + e); return; }
  if (s.me) $("me-name").textContent = s.me.pushName || "+" + phone(s.me.id);
  setStatus(`Sessione ${s.name}: ${s.status}` + (s.engine && s.engine.engine ? ` · ${s.engine.engine}` : ""));
  if (s.status === "WORKING") {
    hidePair();
    if (!state.chats.length) loadChats();
  } else if (s.status === "SCAN_QR_CODE") {
    showPair(null);
  } else if (s.status === "STOPPED" || s.status === "FAILED") {
    showPair(`La sessione è ${s.status}.`, true);
  } else {
    showPair(`Sessione: ${s.status}...`);
  }
}

async function showPair(msg, canStart) {
  $("pair").classList.remove("hidden");
  $("start").classList.toggle("hidden", !canStart);
  $("qr").classList.toggle("hidden", !!msg);
  if (msg) { $("pair-msg").textContent = msg; return; }
  $("pair-msg").innerHTML = "Inquadra il codice con WhatsApp sul telefono:<br><small>Impostazioni → Dispositivi collegati → Collega un dispositivo</small>";
  try { $("qr").src = await api.QR(); } catch (e) { fail("QR", e); }
  // Il QR di WhatsApp scade dopo poco: lo ricarichiamo finché serve.
  clearTimeout(qrTimer);
  qrTimer = setTimeout(refreshSession, 20000);
}

function hidePair() {
  clearTimeout(qrTimer);
  $("pair").classList.add("hidden");
}

// ---------- eventi WAHA ----------

function onEvent(name, p) {
  switch (name) {
    case "message.any": {        // tutti i messaggi, anche i nostri da altri dispositivi
      bumpChat(p);
      if (chatOf(p) === state.current) {
        appendMsg(p);
        if (!p.fromMe) api.MarkSeen(state.current).catch(() => {});
      }
      break;
    }
    case "message.ack": {
      const el = document.querySelector(`[data-ack="${CSS.escape(p.id)}"]`);
      if (el && p.ackName) el.textContent = p.ackName.toLowerCase();
      break;
    }
    case "presence.update": {
      if (p.id !== state.current) break;
      const typing = (p.presences || []).some((x) => x.lastKnownPresence === "typing");
      $("typing").textContent = nameOf(p.id) + " sta scrivendo...";
      $("typing").classList.toggle("hidden", !typing);
      break;
    }
    case "session.status":
      refreshSession();
      break;
  }
}

// ---------- avvio ----------

window.addEventListener("DOMContentLoaded", async () => {
  $("compose").addEventListener("submit", send);
  $("text").addEventListener("input", onKey);
  $("text").addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); $("compose").requestSubmit(); }
  });
  $("search").addEventListener("input", renderChats);
  $("presence").addEventListener("change", (e) => api.SetPresence(e.target.value).catch((err) => fail("presenza", err)));
  $("start").addEventListener("click", () => api.StartSession().then(refreshSession).catch((e) => fail("avvio", e)));

  window.runtime.EventsOn("waha:event", onEvent);
  window.runtime.EventsOn("waha:ws", (s) => { if (s !== "connected") setStatus("Eventi: " + s); else refreshSession(); });

  const rec = await api.Recording();
  if (rec) console.info("registrazione eventi in", rec);
  refreshSession();
});
