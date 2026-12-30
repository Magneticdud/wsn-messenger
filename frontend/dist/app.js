// wsn messenger — frontend senza build: JS puro sopra i binding di Wails.
// window.go.main.App.* sono i metodi di app.go; window.runtime è il runtime Wails.
"use strict";

const api = window.go.main.App;
const $ = (id) => document.getElementById(id);

const state = {
  session: "",      // account scelto: "profilo/sessione"
  sessions: [],     // Account (SessionInfo + id e profilo) di tutti i profili
  byProfile: Object.create(null),    // account per profilo, come li ha dati l'ultimo elenco
  profiles: [],     // nomi dei profili (server WAHA), nell'ordine del config
  down: Object.create(null),         // profili che non hanno risposto all'ultimo elenco: nome → errore
  otherUnread: {},  // messaggi arrivati sugli altri account, per nome
  pairView: "",     // vista aperta nella finestra di collegamento
  pairMode: "qr",   // "qr" o "code" nella finestra di collegamento
  pairDismissed: false, // chiusa a mano: non riaprirla da sola
  ready: false,     // account iniziale già scelto (serve WAHA raggiungibile)
  presences: new Map(),
  subscribed: new Set(),
  subscriptionTimers: new Set(),
  chats: [],        // ChatSummary da WAHA
  chatsGen: 0,      // sale a ogni azzeramento: scarta i caricamenti partiti prima
  meId: "",         // identità (me.id) vista per la sessione scelta, "" se nessuna
  current: null,    // chatId aperta
  seen: new Set(),  // id dei messaggi già mostrati (anti-doppioni)
  unread: new Set(),
  drafts: new Map(), // testo non inviato per account e chat: non segue l'utente altrove
  typingTimer: null,
  typingOn: false,
};

// ---------- utilità ----------

// isGroup, chatOf, claimMessage, bumpChatList: logica pura in logic.js (testata con node --test).
const { convertEmoticons, emoticonParts, PICKER, insertAt, isGroup, chatOf, claimMessage, bumpChatList, pairingChanged, nextMeId, displayId, splitAccount, accountLabel } = window.WsnLogic;

const label = (id) => accountLabel(id, state.profiles.length);

function nameOf(chatId) {
  const c = state.chats.find((c) => c.id === chatId);
  return (c && c.name) || displayId(chatId);
}

function fmtTime(sec) {
  return new Date(sec * 1000).toLocaleTimeString("it-IT", { hour: "2-digit", minute: "2-digit" });
}

function preview(m) {
  if (!m) return "";
  if (m.hasMedia && !m.body) return "📎 allegato";
  return (m.fromMe ? "Tu: " : "") + m.body;
}

// ---------- emoticon MSN ----------

const reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

// emoticonImg: l'immagine MSN di un'emoticon. L'alt è l'emoji, così il testo
// copiato (vedi "copy" all'avvio) e gli screen reader restano quelli veri.
function emoticonImg(e) {
  const img = document.createElement("img");
  img.className = "emo";
  img.src = "emoticons/" + e.file + (e.animated && reducedMotion.matches ? "-static" : "") + ".png";
  img.alt = e.emoji;
  img.title = e.name;
  img.width = img.height = 19;
  img.draggable = false;
  return img;
}

// appendText: aggiunge a `el` il testo di un messaggio così come si mostra:
// scorciatoie convertite ed emoji disegnate con le emoticon MSN. Solo nodi di
// testo e <img> creati qui: il testo non passa mai da innerHTML.
function appendText(el, text) {
  for (const p of emoticonParts(convertEmoticons(text))) el.append(typeof p === "string" ? p : emoticonImg(p));
}

// Copiando dalla conversazione o dalla lista, le emoticon tornano emoji.
function copyWithEmoji(e) {
  const a = document.activeElement;
  if (a && (a.tagName === "TEXTAREA" || a.tagName === "INPUT")) return;
  const sel = window.getSelection();
  if (!sel || !sel.rangeCount || sel.isCollapsed) return;
  const frag = sel.getRangeAt(0).cloneContents();
  const imgs = frag.querySelectorAll("img.emo");
  if (!imgs.length) return;
  for (const img of imgs) img.replaceWith(img.alt);
  const box = document.createElement("div");
  box.style.cssText = "position:fixed;left:-9999px;white-space:pre-wrap";
  box.append(frag);
  document.body.append(box);
  const text = box.innerText;
  box.remove();
  e.clipboardData.setData("text/plain", text);
  e.preventDefault();
}

const connections = new Map();
function setStatus(text) {
  const profile = splitAccount(state.session).profile;
  const connection = connections.get(profile);
  $("statusbar").textContent = connection && connection !== "connected"
    ? `${profile}: ${connection === "connecting" ? "Connessione a WAHA in corso…" : "WAHA non raggiungibile o rete assente. Riconnessione automatica…"}${text.startsWith("⚠") ? " · " + text : ""}`
    : text;
}

// Il WebSocket gestisce il proprio backoff. Questo timer recupera invece
// le letture REST fallite anche quando il WebSocket è rimasto collegato.
const recovery = new Map();
function scheduleRecovery(profile) {
  if (recovery.has(profile)) return;
  const retry = { delay: 1000, timer: null };
  recovery.set(profile, retry);
  const schedule = () => {
    retry.timer = setTimeout(async () => {
      if (!state.profiles.includes(profile)) { recovery.delete(profile); return; }
      let ok = await loadProfile(profile);
      if (ok && splitAccount(state.session).profile === profile) {
        const session = state.session;
        if (!state.ready) await initAccount();
        ok = !state.down[profile] && await refreshSession();
        // Una risposta del vecchio account non recupera quello appena scelto.
        if (state.session !== session && splitAccount(state.session).profile === profile) ok = false;
      } else if (ok && !Object.keys(state.down).length) {
        // L'ultimo server secondario è tornato: togli l'avviso globale.
        await refreshSession();
      }
      if (ok) {
        recovery.delete(profile);
      } else if (recovery.get(profile) === retry) {
        retry.delay = Math.min(retry.delay * 2, 30000);
        schedule();
      }
    }, retry.delay);
  };
  schedule();
}
function fail(where, err) { console.error(where, err); setStatus("⚠ " + where + ": " + err); }

// ---------- lista contatti ----------

function renderChats() {
  const q = $("search").value.trim().toLowerCase();
  const ul = $("chats");
  ul.replaceChildren();
  const list = state.chats.filter((c) => !q || (c.name || c.id).toLowerCase().includes(q));
  $("chat-count").textContent = `(${list.length})`;
  for (const [title, contacts] of [
    ["Online", list.filter(c => !isGroup(c.id) && state.presences.get(c.id))],
    ["Non in linea", list.filter(c => !isGroup(c.id) && !state.presences.get(c.id))],
    ["Gruppi", list.filter(c => isGroup(c.id))],
  ]) {
    const heading = document.createElement("li");
    heading.className = "presence-heading";
    heading.textContent = `${title} (${contacts.length})`;
    ul.append(heading);
    for (const c of contacts) {
      const li = document.createElement("li");
      li.dataset.id = c.id;
      li.classList.toggle("active", c.id === state.current);
      li.classList.toggle("unread", state.unread.has(c.id));
      const dot = document.createElement("span");
      dot.className = "dot" + (isGroup(c.id) ? " group" : state.presences.get(c.id) ? "" : " offline");
      const who = document.createElement("div");
      who.className = "who";
      const name = document.createElement("div");
      name.className = "name";
      name.textContent = c.name || displayId(c.id);
      const last = document.createElement("div");
      last.className = "last";
      appendText(last, preview(c.lastMessage));
      who.append(name, last);
      const avatar = document.createElement("span");
      avatar.className = "contact-avatar";
      avatar.textContent = isGroup(c.id) ? "👥" : "👤";
      if (c.picture) {
        const img = document.createElement("img");
        img.alt = "";
        img.addEventListener("error", () => img.remove());
        img.src = c.picture;
        avatar.append(img);
      }
      li.append(avatar, dot, who);
      li.addEventListener("dblclick", () => openChat(c.id));
      li.addEventListener("click", () => openChat(c.id));
      ul.append(li);
    }
  }
}

async function loadChats() {
  const session = state.session, gen = state.chatsGen;
  try {
    const chats = (await api.Chats(session, 100)) || [];
    // nel frattempo si è cambiato account o telefono: la lista non è più la sua
    if (session !== state.session || gen !== state.chatsGen) return;
    state.chats = chats;
    renderChats();
    subscribeContacts();
  } catch (e) { fail("chat", e); }
}

function subscribeContacts() {
  const session = state.session, gen = state.chatsGen;
  const current = () => session === state.session && gen === state.chatsGen;
  function subscribe(id, retry) {
    if (!current()) return;
    api.SubscribePresence(session, id).catch(err => {
      if (!current()) return;
      if (retry) {
        const timer = setTimeout(() => {
          state.subscriptionTimers.delete(timer);
          subscribe(id, false);
        }, 2000);
        state.subscriptionTimers.add(timer);
        return;
      }
      state.subscribed.delete(id);
      fail("presenza contatto", err);
    });
  }
  for (const c of state.chats) {
    if (isGroup(c.id) || state.subscribed.has(c.id)) continue;
    state.subscribed.add(c.id);
    subscribe(c.id, true);
  }
}

// Porta in cima la chat e aggiorna l'anteprima quando arriva un messaggio.
function bumpChat(m) {
  const r = bumpChatList(state.chats, m, state.current);
  state.chats = r.chats;
  if (r.created) refreshChatSummary(r.chatId);
  subscribeContacts();
  if (r.unread) state.unread.add(r.chatId);
  renderChats();
}

// Enrich only metadata: a response must not overwrite newer live previews/order.
async function refreshChatSummary(id) {
  const session = state.session, gen = state.chatsGen;
  try {
    const chats = (await api.Chats(session, 100)) || [];
    if (session !== state.session || gen !== state.chatsGen) return;
    const summary = chats.find(c => c.id === id);
    const chat = state.chats.find(c => c.id === id);
    if (!summary || !chat) return;
    chat.name = summary.name;
    chat.picture = summary.picture;
    renderChats();
  } catch (e) { fail("foto contatto", e); }
}

// ---------- conversazione ----------

// Cerca solo il testo originale dei messaggi già caricati nella chat attiva.
function searchMessages() {
  const query = $("message-query").value.trim().toLocaleLowerCase("it");
  let count = 0;
  for (const msg of $("log").children) {
    const matches = !query || (msg.dataset.searchText || "").includes(query);
    msg.hidden = !matches;
    if (matches) count++;
  }
  $("message-results").textContent = query ? `${count} ${count === 1 ? "risultato" : "risultati"} nei messaggi caricati` : "Solo messaggi caricati (cronologia caricata e nuovi arrivi)";
}

function resetMessageSearch() {
  $("message-query").value = "";
  searchMessages();
}


function appendMsg(m, before = null) {
  if (!claimMessage(state.seen, m)) return;
  const log = $("log");
  const stick = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  const div = document.createElement("div");
  div.className = "msg" + (m.fromMe ? " mine" : "");
  const hdr = document.createElement("div");
  hdr.className = "hdr";
  const who = document.createElement("b");
  who.textContent = m.fromMe ? "Tu" : (isGroup(state.current) && m.participant ? (m.participantName || displayId(m.participant)) : nameOf(state.current));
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
  appendText(body, m.body); // solo per mostrarlo: il testo inviato non cambia
  div.append(hdr, body);
  div.dataset.searchText = (m.body || "").toLocaleLowerCase("it");
  log.insertBefore(div, before);
  if ($("message-query").value.trim()) searchMessages();
  if (!before && (stick || m.fromMe)) log.scrollTop = log.scrollHeight;
}

// Le bozze stanno con il loro account e la loro chat: un testo scritto per
// una chat non deve restare nel campo quando se ne apre un'altra, magari su
// un altro server, dove finirebbe con un invio.
const draftKey = (session, chat) => session + "\n" + chat;

function keepDraft(session, chat, text) {
  const k = draftKey(session, chat);
  const old = state.drafts.get(k);
  if (text) state.drafts.set(k, old && old !== text ? text + "\n" + old : text);
}

// saveDraft mette da parte quello che c'è nel campo e lo svuota.
function saveDraft() {
  const ta = $("text");
  if (state.session && state.current) {
    state.drafts.delete(draftKey(state.session, state.current));
    keepDraft(state.session, state.current, ta.value.trim() ? ta.value : "");
  }
  ta.value = "";
}

let historyPage = null;
async function loadOlder() {
 const h = historyPage, log = $("log");
 if (!h || h.busy || h.done || state.current !== h.id || state.session !== h.session) return;
 h.busy = true;
 try {
  const msgs = await api.MessagesPage(h.session, h.id, 50, h.offset) || [];
  if (historyPage !== h || state.current !== h.id || state.session !== h.session) return;
  const height = log.scrollHeight, top = log.scrollTop, first = log.firstChild;
  for (const m of msgs) appendMsg(m, first);
  h.offset += msgs.length; h.done = msgs.length < 50;
  log.scrollTop = top + log.scrollHeight - height;
 } catch(e) { if (historyPage === h) fail("cronologia", e); }
 finally { h.busy = false; }
}

async function openChat(id) {
 const h = historyPage = {session: state.session, id, offset: 0, busy: true, done: false};
  saveDraft();
  state.current = id;
  const k = draftKey(state.session, id);
  closePicker();
  $("text").value = state.drafts.get(k) || "";
  state.drafts.delete(k);
  state.unread.delete(id);
  state.seen.clear();
  const c = state.chats.find((c) => c.id === id) || {};
  for (const el of ["convo-head", "log", "compose", "message-search"]) $(el).classList.remove("hidden");
  $("empty").classList.add("hidden");
  $("typing").classList.add("hidden");
  $("peer-name").textContent = nameOf(id);
  $("peer-sub").textContent = displayId(id);
  $("peer-pic").onerror = () => $("peer-pic").classList.add("hidden");
  $("peer-pic").src = c.picture || "";
  $("peer-pic").classList.toggle("hidden", !c.picture);
  $("log").replaceChildren();
  resetMessageSearch();
  renderChats();
  $("text").focus();
  const session = state.session;
  try {
    const msgs = (await api.Messages(session, id, 50)) || [];
    if (historyPage !== h || state.current !== id || state.session !== session) return;
    h.offset = msgs.length; h.done = msgs.length < 50; h.busy = false;
    for (const m of msgs) appendMsg(m);
    $("log").scrollTop = $("log").scrollHeight;
    api.MarkSeen(session, id).catch((e) => console.warn("sendSeen", e));
  } catch (e) { if (historyPage === h) { h.busy = false; fail("messaggi", e); } }
}

async function send(ev) {
  ev.preventDefault();
  const ta = $("text");
  const text = ta.value.trim();
  if (!text || !state.current) return;
  ta.value = "";
  stopTyping();
  const session = state.session, chat = state.current;
  const linked = trackDevice(session);
  try {
    const m = await api.SendText(session, chat, text);
    if (!linked()) return;
    if (m && m.id && state.session === session && state.current === chat) { appendMsg(m); bumpChat(m); }
  } catch (e) {
    if (!linked()) return;
    // Il testo torna alla sua chat: nel campo se è ancora aperta, altrimenti
    // nella sua bozza, così non parte da un altro account o verso un'altra chat.
    if (state.session === session && state.current === chat) ta.value = ta.value ? text + "\n" + ta.value : text;
    else keepDraft(session, chat, text);
    fail(`invio a ${nameOf(chat)} (${label(session)})`, e);
  }
}

// ---------- picker delle emoticon ----------

function closePicker() {
  $("picker").classList.add("hidden");
  $("emoticons").setAttribute("aria-expanded", "false");
}

function buildPicker() {
  const grid = $("picker");
  for (const p of PICKER) {
    const e = p.emoji;
    const b = document.createElement("button");
    b.type = "button";
    b.className = "emoji";
    b.title = p.name;
    b.setAttribute("aria-label", p.name);
    const img = emoticonImg(p);
    img.alt = "";
    b.append(img);
    // mousedown: il campo di testo non perde il cursore
    b.addEventListener("mousedown", (ev) => ev.preventDefault());
    b.addEventListener("click", () => {
      const ta = $("text");
      const r = insertAt(ta.value, ta.selectionStart, ta.selectionEnd, e);
      ta.value = r.text;
      ta.setSelectionRange(r.caret, r.caret);
      ta.focus();
      onKey();
      closePicker();
    });
    grid.append(b);
  }
  $("emoticons").addEventListener("click", () => {
    const open = $("picker").classList.toggle("hidden") === false;
    $("emoticons").setAttribute("aria-expanded", String(open));
  });
  document.addEventListener("mousedown", (e) => {
    if (!e.target.closest("#picker, #emoticons")) closePicker();
  });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") closePicker(); });
}

// "sta scrivendo..." verso l'altro: acceso alla prima battuta, spento dopo 4 s di pausa.
function onKey() {
  if (!state.current) return;
  if (!state.typingOn) {
    state.typingOn = true;
    api.Typing(state.session, state.current, true).catch(() => {});
  }
  clearTimeout(state.typingTimer);
  state.typingTimer = setTimeout(stopTyping, 4000);
}
function stopTyping() {
  clearTimeout(state.typingTimer);
  if (state.typingOn && state.current) api.Typing(state.session, state.current, false).catch(() => {});
  state.typingOn = false;
}

// ---------- chiavi di sessione ----------
const devices = new Map();
const suspendedDevices = [];

// Lo stesso nome può essere riutilizzato su un altro server dopo lo scollegamento.
function trackDevice(session) {
  const { profile } = splitAccount(session);
  const original = devices.get(profile);
  return () => devices.get(profile) === original;
}

const staticProfiles = () => state.profiles.filter(p => !devices.has(p));
let editingDevice = false;

function renderDevices() {
  const list = $("device-list");
  list.replaceChildren();
  for (const { name, session, keyId } of suspendedDevices) {
    const warning = document.createElement("p");
    warning.textContent = name + "/" + session + " · ID " + keyId +
      " · Sospeso. Rinomina il profilo omonimo in config.json e riavvia WSN per gestire questa chiave.";
    list.append(warning);
  }
  if (!devices.size && !suspendedDevices.length) list.textContent = "Nessuna chiave creata da WSN.";
  for (const { name, session, keyId } of devices.values()) {
    const row = document.createElement("div");
    row.className = "row";
    const info = document.createElement("span");
    info.textContent = name + "/" + session + " · ID " + keyId;
    const remove = document.createElement("button");
    remove.className = "send";
    remove.textContent = "Scollega…";
    remove.onclick = () => {
      $("device-admin").value = "";
      info.textContent = "Scollegare " + name + "/" + session + "? La chiave resterà attiva su WAHA.";
      remove.textContent = "Scollega";
      remove.onclick = () => editDevice(name);
      const cancel = document.createElement("button");
      cancel.className = "send";
      cancel.textContent = "Annulla";
      cancel.onclick = renderDevices;
      row.append(cancel);
    };
    row.append(info, remove);
    list.append(row);
  }
}

function openDevices() {
  renderDevices();
  $("device-result").textContent = "";
  $("devices").showModal();
  $("device-name").focus();
}

// Il primo dispositivo sostituisce localhost implicito. L'ultimo lo ripristina.
async function syncProfiles() {
  const profiles = await api.Profiles();
  for (const old of state.profiles) {
    if (profiles.includes(old)) continue;
    delete state.byProfile[old];
    delete state.down[old];
    profileLoads.delete(old);
  }
  state.profiles = profiles;
  state.sessions = profiles.flatMap(p => state.byProfile[p] || []);
}

async function editDevice(removeName) {
  if (editingDevice) return;
  editingDevice = true;
  const disable = flag => $("devices").querySelectorAll("button,input").forEach(el => el.disabled = flag);
  disable(true);
  const result = $("device-result");
  result.textContent = removeName ? "Scollegamento…" : "Creazione della chiave…";
  try {
    if (removeName) {
      const keyId = await api.RemoveDeviceProfile(removeName);
      result.textContent = "Profilo scollegato. Revoca la chiave " + keyId + " nella dashboard WAHA.";
      devices.delete(removeName);
      await syncProfiles();
      const prefix = removeName + "/";
      if (state.session.startsWith(prefix)) {
        hidePair();
        switchAccount(state.sessions[0]?.id || await api.DefaultSession());
        loadProfile(splitAccount(state.session).profile);
      } else renderAccounts();
      for (const k of state.drafts.keys()) if (k.startsWith(prefix)) state.drafts.delete(k);
      for (const k of Object.keys(state.otherUnread)) if (k.startsWith(prefix)) delete state.otherUnread[k];
    } else {
      const name = $("device-name").value;
      const session = $("device-session").value;
      const request = api.AddDeviceProfile(name, $("device-url").value, session, $("device-admin").value, $("lan-consent").checked);
      $("device-admin").value = "";
      const keyId = await request;
      result.textContent = "Profilo collegato. ID chiave " + keyId;
      $("device-form").reset();
      devices.set(name, { name, session, keyId });
      await syncProfiles();
      state.ready = true;
      hidePair();
      switchAccount(name + "/" + session);
      loadProfile(name);
    }
    renderDevices();
  } catch (e) {
    result.textContent = String(e);
  } finally {
    $("device-admin").value = "";
    disable(false);
    editingDevice = false;
    result.scrollIntoView({ block: "nearest" });
  }
}

// ---------- account ----------

const STATUS_ICON = { WORKING: "🟢", SCAN_QR_CODE: "🔗", STARTING: "⏳", STOPPED: "⚪", FAILED: "🔴" };
const NEW_ACCOUNT = "\u0000new";

// Gli account si chiedono a ogni profilo per conto suo: un server lento o giù
// non fa aspettare gli altri, e il menu si aggiorna man mano che rispondono.
// Le chiamate ravvicinate per lo stesso profilo (es. una raffica di
// session.status) si accodano a quella in corso: al massimo una in più.
const profileLoads = new Map(); // profilo → { running, queued }

// loadProfile aggiorna gli account di un profilo; false se il server non risponde.
function loadProfile(profile) {
  if (!state.profiles.includes(profile)) return Promise.resolve(false);
  let l = profileLoads.get(profile);
  if (!l) profileLoads.set(profile, (l = { running: null, queued: null }));
  if (!l.running) {
    l.running = fetchProfile(profile).finally(() => { l.running = null; });
    return l.running;
  }
  if (!l.queued) l.queued = l.running.then(() => { l.queued = null; return loadProfile(profile); });
  return l.queued;
}

async function fetchProfile(profile) {
  const device = devices.get(profile);
  let ok = true;
  try {
    const sessions = await api.ProfileSessions(profile);
    if (!state.profiles.includes(profile) || device !== devices.get(profile)) return false;
    state.byProfile[profile] = sessions || [];
    delete state.down[profile];
  } catch (e) {
    if (!state.profiles.includes(profile) || device !== devices.get(profile)) return false;
    delete state.byProfile[profile];
    state.down[profile] = String(e);
    console.error("account", profile, e);
    ok = false;
    scheduleRecovery(profile);
  }
  state.sessions = state.profiles.flatMap((p) => state.byProfile[p] || []);
  const down = Object.keys(state.down);
  if (down.length) setStatus("⚠ non risponde: " + down.join(", "));
  renderAccounts();
  return ok;
}

function renderAccounts() {
  const sel = $("account");
  sel.replaceChildren();
  const list = [...state.sessions];
  if (state.session && !list.some((s) => s.id === state.session)) {
    // configurato ma non ancora sul server
    const { profile, session } = splitAccount(state.session);
    list.push({ id: state.session, profile, name: session, status: "" });
  }
  // Con più profili gli account stanno in gruppi, uno per server.
  const multi = state.profiles.length > 1;
  const groups = new Map();
  const group = (profile) => {
    if (!groups.has(profile)) {
      const g = document.createElement("optgroup");
      g.label = profile;
      groups.set(profile, g);
      sel.append(g);
    }
    return groups.get(profile);
  };
  for (const s of list) {
    const parent = multi ? group(s.profile) : sel;
    const who = s.me && (s.me.pushName || displayId(s.me.id));
    const n = state.otherUnread[s.id];
    const text = `${STATUS_ICON[s.status] || "❔"} ${s.name}` + (who ? ` — ${who}` : "") + (n ? ` (${n})` : "");
    parent.append(new Option(text, s.id, false, s.id === state.session));
  }
  // Un server giù resta nel menu, così si vede perché i suoi account mancano.
  if (multi) {
    for (const [profile, err] of Object.entries(state.down)) {
      const o = new Option("⚠ server non raggiungibile", "", false, false);
      o.disabled = true;
      o.title = err;
      group(profile).append(o);
    }
  }
  if (staticProfiles().length) sel.append(new Option("➕ Nuovo account…", NEW_ACCOUNT));
  sel.value = state.session;
}

// Svuota l'interfaccia della conversazione: serve quando si cambia account.
function resetConvo() {
  stopTyping();
  Object.assign(state, { chats: [], current: null });
  state.chatsGen++;
  state.presences.clear();
  state.subscribed.clear();
  for (const timer of state.subscriptionTimers) clearTimeout(timer);
  state.subscriptionTimers.clear();
  state.seen.clear();
  state.unread.clear();
  for (const el of ["convo-head", "log", "compose", "message-search", "typing"]) $(el).classList.add("hidden");
  $("empty").classList.remove("hidden");
  $("log").replaceChildren();
  resetMessageSearch();
  $("text").value = "";
  $("me-name").textContent = "wsn messenger";
  renderChats();
}

function switchAccount(name) {
  stopTyping(); // finché state.session è ancora il vecchio account
  saveDraft();
  state.session = name;
  api.RememberSession(name).catch((e) => console.warn("ultimo account non salvato", e));
  delete state.otherUnread[name];
  state.pairDismissed = false;
  state.pairMode = "qr";
  clearPairOutput();
  resetConvo();
  state.meId = ""; // l'identità appartiene all'account, non si confronta con quella di un altro
  renderAccounts();
  refreshSession();
}

// ---------- sessione e collegamento ----------

let pairTimer = null;

const statusLoads = new Map();
function refreshSession() {
  const session = state.session;
  let load = statusLoads.get(session);
  if (!load) statusLoads.set(session, (load = { running: null, queued: null }));
  if (!load.running) {
    load.running = fetchSession().finally(() => { load.running = null; });
    return load.running;
  }
  // Un evento arrivato durante la lettura potrebbe essere più recente della
  // risposta in volo: conserva una lettura finale senza sovrapporle.
  if (!load.queued) load.queued = load.running.then(() => {
    load.queued = null;
    return state.session === session ? refreshSession() : true;
  });
  return load.queued;
}

async function fetchSession() {
  const session = state.session;
  const linked = trackDevice(session);
  let s;
  try {
    s = await api.Status(session);
  } catch (e) {
    if (!linked() || session !== state.session) return;
    if (String(e).includes("HTTP 404")) {
      setStatus(`L'account ${label(session)} non esiste sul server`);
      if (devices.has(splitAccount(session).profile)) {
        showPair("msg", { msg: "Sessione assente. Ricreala su WAHA con una chiave admin." });
        return true;
      }
      showPair("msg", { msg: `L'account «${label(session)}» non esiste ancora sul server WAHA.`, start: "Crea e avvia" });
      return true;
    } else {
      scheduleRecovery(splitAccount(session).profile);
      fail("WAHA non raggiungibile — nuovo tentativo automatico", e);
      showPair("msg", { msg: "WAHA non raggiungibile: " + e });
    }
    return false;
  }
  if (!linked() || session !== state.session) return true;
  if (pairingChanged(state.meId, s)) {
    // Un altro abbinamento (o un altro telefono): chat, anteprime e nomi a video
    // sono del precedente. Si salva la bozza, si azzera e si ricarica al WORKING.
    saveDraft();
    resetConvo();
  }
  state.meId = nextMeId(state.meId, s);
  if (s.me) $("me-name").textContent = s.me.pushName || displayId(s.me.id);
  setStatus(`${label(session)}: ${s.status}` + (s.engine && s.engine.engine ? ` · ${s.engine.engine}` : ""));
  if (state.pairView === "new") return true; // non portare via il modulo a chi sta scrivendo
  if (s.status === "WORKING") {
    state.pairDismissed = false; // se si scollega, la finestra deve tornare
    hidePair();
    if (!state.chats.length) loadChats();
  } else if (s.status === "SCAN_QR_CODE") {
    showPair("link");
  } else if (s.status === "STOPPED" || s.status === "FAILED") {
    showPair("msg", { msg: `L'account «${label(session)}» è ${s.status === "FAILED" ? "in errore" : "fermo"}.`, start: "Avvia sessione" });
  } else {
    showPair("msg", { msg: `Avvio di «${label(session)}»: ${s.status}...` });
    schedulePairRefresh(3000);
  }
  return true;
}

// showPair apre la finestra in una delle viste: "msg" (testo e forse un
// bottone di avvio), "link" (QR o codice) o "new" (nuovo account).
// Le viste automatiche non si riaprono se l'utente l'ha chiusa.
async function showPair(view, { msg = "", start = "", forced = false } = {}) {
  if (!forced && (state.pairDismissed || state.pairView === "new")) return;
  state.pairView = view;
  $("pair").classList.remove("hidden");
  $("pair-title").textContent = view === "new" ? "Nuovo account" : `Accedi a wsn messenger — ${label(state.session)}`;
  $("pair-msg").textContent = msg;
  $("pair-msg").classList.toggle("hidden", !msg);
  $("pair-link").classList.toggle("hidden", view !== "link");
  $("new-form").classList.toggle("hidden", view !== "new");
  $("start").textContent = start;
  $("start").classList.toggle("hidden", !start);
  // Senza nessun account sul server non c'è niente dietro la finestra.
  $("pair-close").classList.toggle("hidden", view === "new" && !state.sessions.length);
  if (view === "new") { renderNewProfile(); $("new-name").focus(); return; }
  if (view === "link") {
    setPairMode(state.pairMode);
    // Il QR di WhatsApp scade dopo poco: si ricarica finché serve.
    schedulePairRefresh(20000);
  }
}

// Il server su cui creare l'account: visibile anche se quello attivo è limitato,
// e di default è quello dell'account aperto.
function renderNewProfile() {
  const sel = $("new-profile");
  const profiles = staticProfiles();
  sel.replaceChildren(...profiles.map((p) => new Option(p, p)));
  const current = splitAccount(state.session).profile;
  sel.value = profiles.includes(current) ? current : profiles[0];
  $("new-profile-row").classList.toggle("hidden", profiles.length < 2 && profiles.includes(current));
}

async function setPairMode(mode) {
  state.pairMode = mode;
  for (const t of document.querySelectorAll(".tab")) t.classList.toggle("active", t.dataset.mode === mode);
  $("mode-qr").classList.toggle("hidden", mode !== "qr");
  $("mode-code").classList.toggle("hidden", mode !== "code");
  if (mode === "code") return;
  const session = state.session;
  const linked = trackDevice(session);
  try {
    const src = await api.QR(session);
    if (linked() && session === state.session) $("qr").src = src;
  } catch (e) {
    if (!linked() || session !== state.session) return;
    $("qr").removeAttribute("src"); // mai lasciare in vista un QR scaduto
    fail("QR", e);
  }
}

// Toglie QR, codice e numero dell'account precedente.
function clearPairOutput() {
  $("qr").removeAttribute("src");
  $("pair-code").textContent = "";
  $("code-out").classList.add("hidden");
  $("phone").value = "";
}

function schedulePairRefresh(ms) {
  clearTimeout(pairTimer);
  pairTimer = setTimeout(refreshSession, ms);
}

function hidePair() {
  clearTimeout(pairTimer);
  state.pairView = "";
  $("pair").classList.add("hidden");
  clearPairOutput();
}

async function requestCode(ev) {
  ev.preventDefault();
  const btn = $("code-form").querySelector("button");
  const session = state.session;
  const linked = trackDevice(session);
  btn.disabled = true;
  $("code-out").classList.remove("hidden");
  $("pair-code").textContent = "...";
  try {
    const code = await api.RequestCode(session, $("phone").value);
    if (linked() && session === state.session) $("pair-code").textContent = code;
  } catch (e) {
    if (!linked() || session !== state.session) return;
    $("pair-code").textContent = "";
    $("code-out").classList.add("hidden");
    fail("codice", e);
    $("pair-msg").textContent = "Codice non ottenuto: " + e;
    $("pair-msg").classList.remove("hidden");
  } finally { btn.disabled = false; }
}

async function createAccount(ev) {
  ev.preventDefault();
  const name = $("new-name").value.trim();
  const profile = $("new-profile").value || state.profiles[0];
  const id = `${profile}/${name}`;
  try {
    await api.CreateSession(id);
  } catch (e) {
    $("pair-msg").textContent = "Account non creato: " + e;
    $("pair-msg").classList.remove("hidden");
    return;
  }
  $("new-name").value = "";
  hidePair(); // switchAccount riapre la finestra sul collegamento
  switchAccount(id);
  loadProfile(profile); // il menu lo segna appena il suo server risponde
}

async function startSession() {
  try {
    await api.StartSession(state.session);
  } catch (e) { fail("avvio", e); return; }
  await loadProfile(splitAccount(state.session).profile);
  refreshSession();
}

// ---------- eventi WAHA ----------

function onEvent(name, session, p) {
  if (name === "session.status") {
    loadProfile(splitAccount(session).profile);
    if (session === state.session) refreshSession();
    return;
  }
  if (session !== state.session) {
    // Un altro account: solo il contatore nel selettore.
    if (name === "message.any" && !p.fromMe) {
      state.otherUnread[session] = (state.otherUnread[session] || 0) + 1;
      renderAccounts();
    }
    return;
  }
  switch (name) {
    case "message.any": {        // tutti i messaggi, anche i nostri da altri dispositivi
      bumpChat(p);
      if (chatOf(p) === state.current) {
        appendMsg(p);
        if (!p.fromMe) api.MarkSeen(session, state.current).catch(() => {});
      }
      break;
    }
    case "message.ack": {
      const el = document.querySelector(`[data-ack="${CSS.escape(p.id)}"]`);
      if (el && p.ackName) el.textContent = p.ackName.toLowerCase();
      break;
    }
    case "presence.update": {
      if (!isGroup(p.id)) {
        state.presences.set(p.id, (p.presences || []).some(x => ["online", "typing", "recording"].includes(x.lastKnownPresence)));
        renderChats();
      }
      if (p.id !== state.current) break;
      const typing = (p.presences || []).some((x) => x.lastKnownPresence === "typing");
      $("typing").textContent = nameOf(p.id) + " sta scrivendo...";
      $("typing").classList.toggle("hidden", !typing);
      break;
    }
  }
}

// ---------- avvio ----------

window.addEventListener("DOMContentLoaded", async () => {
  buildPicker();
  document.addEventListener("copy", copyWithEmoji);
  $("compose").addEventListener("submit", send);
  $("text").addEventListener("input", onKey);
  $("text").addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); $("compose").requestSubmit(); }
  });
  $("log").addEventListener("scroll", () => { if ($("log").scrollTop < 40) loadOlder(); });
  $("search").addEventListener("input", renderChats);
  $("message-query").addEventListener("input", searchMessages);
  $("message-query").addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") {
      ev.preventDefault();
      resetMessageSearch();
      $("text").focus();
    }
  });
  $("presence").addEventListener("change", (e) => api.SetPresence(state.session, e.target.value).catch((err) => fail("presenza", err)));
  $("start").addEventListener("click", startSession);
  $("pair-close").addEventListener("click", () => {
    // Chiudere "nuovo account" torna all'account di prima, che può avere
    // ancora bisogno del collegamento; le altre viste restano chiuse.
    if (state.pairView === "new") { hidePair(); refreshSession(); return; }
    state.pairDismissed = true;
    hidePair();
  });
  $("statusbar").addEventListener("click", () => { state.pairDismissed = false; refreshSession(); });
  $("code-form").addEventListener("submit", requestCode);
  $("new-form").addEventListener("submit", createAccount);
  for (const t of document.querySelectorAll(".tab")) {
    t.addEventListener("click", () => {
      setPairMode(t.dataset.mode);
      if (t.dataset.mode === "code") $("phone").focus();
    });
  }
  $("account").addEventListener("change", (e) => {
    const v = e.target.value;
    if (v === NEW_ACCOUNT) {
      e.target.value = state.session;
      showPair("new", { forced: true });
    } else if (v !== state.session) {
      switchAccount(v);
    }
  });

  window.runtime.EventsOn("waha:event", onEvent);
  window.runtime.EventsOn("waha:ws", onConnection);

  const rec = await api.Recording();
  if (rec) console.info("registrazione eventi in", rec);

  state.profiles = (await api.Profiles()) || [];
  for (const device of await api.DeviceProfiles()) {
    if (device.suspended) suspendedDevices.push(device);
    else devices.set(device.name, device);
  }
  state.session = await api.DefaultSession();
  $("manage").disabled = false;
  $("manage").onclick = $("pair-manage").onclick = openDevices;
  $("devices-close").onclick = () => $("devices").close();
  $("devices").oncancel = e => { if (editingDevice) e.preventDefault(); };
  $("devices").onclose = () => $("device-form").reset();
  const consent = $("lan-consent");
  function resetConsent(required) {
    consent.checked = false;
    consent.required = required;
    $("lan-warning").hidden = !required;
  }
  $("device-url").oninput = () => resetConsent(window.WsnLogic.needsLANConsent($("device-url").value));
  $("device-name").oninput = $("device-session").oninput = () => { consent.checked = false; };
  $("device-form").onreset = () => resetConsent(false);
  $("device-form").onsubmit = e => { e.preventDefault(); editDevice(); };
  initAccount();
});

// initAccount sceglie l'account iniziale: quello del config se esiste,
// altrimenti il primo collegato dello stesso server; senza nessun account su
// quel server propone di crearne uno. Aspetta solo il server dell'account
// scelto: gli altri riempiono il menu quando rispondono.
// Se quel server non risponde, ci riprova quando il suo WebSocket si collega.
// Se nel frattempo l'utente ha scelto un altro account dal menu, la sua
// scelta vince: l'avvio finisce lì, senza riportarlo sul server di prima.
let initRunning = null;
let initTried = false; // gli altri server si chiedono una volta sola: poi li aggiorna il loro WebSocket

function initAccount() {
  if (!initRunning) initRunning = doInitAccount().finally(() => { initRunning = null; });
  return initRunning;
}

async function doInitAccount() {
  const start = state.session;
  const { profile } = splitAccount(start);
  const others = state.profiles.filter((p) => p !== profile);
  if (!initTried) others.forEach(loadProfile);
  initTried = true;
  const ok = await loadProfile(profile);
  if (state.session !== start) { state.ready = true; return; } // ha scelto l'utente
  if (!ok) { refreshSession(); return; } // mostra l'errore
  state.ready = true;
  // Si ripiega solo su un account dello stesso server: passare a un altro
  // server dev'essere una scelta esplicita dal menu.
  const same = state.byProfile[profile] || [];
  if (!same.length && !others.length) {
    renderAccounts();
    showPair("new", { forced: true, msg: "Sul server non c'è ancora nessun account." });
    return;
  }
  if (same.length && !same.some((s) => s.id === state.session)) {
    const pick = same.find((s) => s.status === "WORKING") || same[0];
    switchAccount(pick.id);
    return;
  }
  renderAccounts();
  return refreshSession();
}

function onConnection(s, profile) {
  connections.set(profile, s);
  if (s !== "connected") {
    if (splitAccount(state.session).profile === profile) setStatus("");
    return;
  }
  // Finché l'avvio non è riuscito, solo il server dell'account scelto lo
  // ritenta: un altro server che si ricollega aggiorna solo i suoi account.
  if (!state.ready && splitAccount(state.session).profile === profile) { initAccount(); return; }
  loadProfile(profile);
  if (splitAccount(state.session).profile === profile) refreshSession();
}
