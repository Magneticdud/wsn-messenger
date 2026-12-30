"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

function fixture(subscribe = async () => {}) {
  const timers = new Map();
  const delays = [];
  let timerID = 0;
  const calls = [];
  const elements = new Map();
  const element = () => ({ value: "", textContent: "", children: [], classList: { add() {}, remove() {}, toggle() {} }, replaceChildren() {} });
  const context = vm.createContext({
    window: {
      go: { main: { App: { SubscribePresence: async (...args) => { calls.push(args); return subscribe(...args); } } } },
      WsnLogic: require("../dist/logic.js"),
      matchMedia: () => ({ matches: false }), addEventListener() {},
    },
    document: { getElementById(id) { if (!elements.has(id)) elements.set(id, element()); return elements.get(id); } },
    console, setTimeout(fn, delay) { delays.push(delay); const id = ++timerID; timers.set(id, fn); return id; }, clearTimeout(id) { timers.delete(id); },
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "../dist/app.js"), "utf8"), context);
  vm.runInContext('renderChats = () => {}; stopTyping = () => {}; state.session = "alpha/default";', context);
  return { calls, timers, delays, tick() { const pending = [...timers.values()]; timers.clear(); pending.forEach(fn => fn()); }, run: source => vm.runInContext(source, context) };
}

test("subscribe: contacts only, once per account, renewed after account reset", () => {
  const f = fixture();
  f.run('state.chats = [{id:"123@c.us"}, {id:"group@g.us"}]; subscribeTyping("group@g.us"); subscribeTyping("123@c.us"); subscribeTyping("123@c.us");');
  assert.deepEqual(f.calls, [["alpha/default", "123@c.us"]]);
  f.run('resetConvo(); state.session = "beta/default"; state.chats = [{id:"123@c.us"}]; subscribeTyping("123@c.us");');
  assert.deepEqual(f.calls, [["alpha/default", "123@c.us"], ["beta/default", "123@c.us"]]);
});

test("typing only updates the open conversation", () => {
  const f = fixture();
  f.run(`state.current = "123@c.us";
    let hidden = true;
    $("typing").classList.toggle = (_, value) => hidden = value;
    const event = {id:state.current, presences:[{lastKnownPresence:"typing"}]};
    onEvent("presence.update", state.session, event);`);
  assert.equal(f.run("hidden"), false);
  f.run('onEvent("presence.update", state.session, {id:"other@c.us"})');
  assert.equal(f.run("hidden"), false);
  f.run('onEvent("presence.update", state.session, {id:state.current})');
  assert.equal(f.run("hidden"), true);
});

const flush = () => new Promise(resolve => setImmediate(resolve));

test("subscribe retries a transient failure once without incoming messages", async () => {
  let attempts = 0;
  const f = fixture(async () => { if (++attempts === 1) throw Error("temporary"); });
  f.run('state.chats = [{id:"123@c.us"}]; subscribeTyping("123@c.us");');
  await flush();
  assert.equal(f.timers.size, 1);
  f.tick();
  await flush();
  assert.equal(attempts, 2);
  assert.equal(f.timers.size, 0);
});

test("subscribe retry is bounded and cancelled by account reset", async () => {
  const f = fixture(async () => { throw Error("temporary"); });
  f.run('state.chats = [{id:"123@c.us"}]; subscribeTyping("123@c.us");');
  await flush();
  f.tick();
  await flush();
  assert.equal(f.calls.length, 2);
  assert.equal(f.timers.size, 0);
  f.run('subscribeTyping("123@c.us");');
  await flush();
  const stale = [...f.timers.values()][0];
  f.run('resetConvo(); state.session = "beta/default";');
  assert.equal(f.timers.size, 0);
  stale();
  await flush();
  assert.equal(f.calls.length, 3);
});

test("syncProfiles elimina localhost e ignora la risposta arrivata dopo il cambio", async () => {
  const f = fixture();
  await f.run(`(async () => {
    state.profiles = ["waha"];
    state.down.waha = "offline";
    state.byProfile.waha = [{id:"waha/default"}];
    api.Profiles = async () => ["desk"];
    let finish;
    api.ProfileSessions = () => new Promise(resolve => { finish = resolve; });
    const pending = loadProfile("waha");
    await syncProfiles();
    finish([{id:"waha/default"}]);
    await pending;
  })()`);
  assert.equal(f.run("state.profiles.join()"), "desk");
  assert.equal(f.run("state.sessions.length"), 0);
  assert.equal(f.run("state.down.waha || state.byProfile.waha"), undefined);
  assert.equal(f.run('profileLoads.has("waha")'), false);
});

test("una nuova chiave con lo stesso nome non riceve QR, codice o bozza precedenti", async () => {
  const f = fixture();
  await f.run(`(async () => {
    devices.set("alpha", {keyId:"old"});
    document.querySelectorAll = () => [];
    $("code-form").querySelector = () => ({});
    api.QR = async () => "qr-old";
    api.RequestCode = async () => "code-old";
    api.SendText = async () => { throw Error("offline"); };
    state.current = "chat";
    $("text").value = "testo precedente";
    const ev = {preventDefault() {}};
    const pending = [setPairMode("qr"), requestCode(ev), send(ev)];
    devices.delete("alpha");
    devices.set("alpha", {keyId:"new"});
    $("pair-code").textContent = "";
    await Promise.all(pending);
  })()`);
  assert.equal(f.run('$("qr").src'), undefined);
  assert.equal(f.run('$("pair-code").textContent'), "");
  assert.equal(f.run('$("text").value'), "");
  assert.equal(f.run("state.drafts.size"), 0);
});

test("l'invio fallito dopo lo scollegamento non ricrea una bozza", async () => {
  const f = fixture();
  await f.run(`(async () => {
    devices.set("alpha", {keyId:"old"});
    state.current = "chat";
    $("text").value = "testo precedente";
    api.SendText = async () => { throw Error("offline"); };
    const pending = send({preventDefault() {}});
    devices.delete("alpha");
    state.session = "beta/default";
    await pending;
  })()`);
  assert.equal(f.run("state.drafts.size"), 0);
});

test("recupero REST automatico: un timer e nessuna richiesta concorrente per profilo", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha"];
    state.ready = true;
    renderAccounts = () => {};
    refreshSession = async () => true;
    let attempts = 0, active = 0, maximum = 0, release;
    api.ProfileSessions = async () => {
      attempts++; active++; maximum = Math.max(maximum, active);
      try {
        if (attempts === 1) throw Error("rete assente");
        if (attempts === 2) await new Promise(resolve => { release = resolve; });
        return [{id:"alpha/default", status:"WORKING"}];
      } finally { active--; }
    };
    loadProfile("alpha");
  `);
  await flush();
  assert.equal(f.timers.size, 1);
  f.run('scheduleRecovery("alpha"); scheduleRecovery("alpha");');
  assert.equal(f.timers.size, 1);
  f.tick();
  f.run('loadProfile("alpha"); loadProfile("alpha");');
  assert.equal(f.run('attempts'), 2);
  f.run('release();');
  await flush();
  assert.equal(f.run('maximum'), 1);
  assert.equal(f.run('state.down.alpha'), undefined);
  assert.equal(f.run('recovery.size'), 0);
  assert.equal(f.timers.size, 0);
});

test("disconnessione chiara e persistente anche se arriva uno stato account", () => {
  const f = fixture();
  f.run('onConnection("disconnected: sensitive internal URL", "alpha"); setStatus("default: WORKING");');
  assert.match(f.run('$("statusbar").textContent'), /WAHA non raggiungibile.*Riconnessione automatica/);
  assert.doesNotMatch(f.run('$("statusbar").textContent'), /sensitive/);
  f.run('onConnection("connecting", "alpha");');
  assert.match(f.run('$("statusbar").textContent'), /Connessione a WAHA/);
});


test("recupero conserva il backoff quando solo Status fallisce e serializza Status", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha"]; state.ready = true;
    renderAccounts = () => {}; showPair = () => {};
    api.ProfileSessions = async () => [];
    let statusCalls = 0, releaseStatus;
    api.Status = async () => { statusCalls++; await new Promise(resolve => { releaseStatus = resolve; }); throw Error("rete"); };
    scheduleRecovery("alpha");
  `);
  f.tick(); await flush();
  f.run('refreshSession(); refreshSession();');
  assert.equal(f.run('statusCalls'), 1);
  f.run('releaseStatus();'); await flush();
  assert.equal(f.run('statusCalls'), 2); // lettura finale accodata
  f.run('releaseStatus();'); await flush();
  assert.deepEqual(f.delays, [1000, 2000]);
  f.tick(); await flush();
  f.run('releaseStatus();'); await flush();
  assert.deepEqual(f.delays, [1000, 2000, 4000]);
});


test("account assente dopo outage termina il recupero invece di ritentare il 404", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha"]; state.ready = true;
    renderAccounts = () => {}; showPair = () => {};
    api.ProfileSessions = async () => [];
    api.Status = async () => { throw Error("HTTP 404"); };
    scheduleRecovery("alpha");
  `);
  f.tick(); await flush();
  assert.equal(f.run('recovery.size'), 0);
  assert.equal(f.timers.size, 0);
});


test("cambio account durante recovery conserva il retry per il nuovo account", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha"]; state.ready = true;
    renderAccounts = () => {}; showPair = () => {}; hidePair = () => {}; loadChats = () => {};
    api.ProfileSessions = async () => [];
    let releaseA, bCalls = 0;
    api.Status = async session => {
      if (session === "alpha/default") return await new Promise(resolve => { releaseA = resolve; });
      if (++bCalls === 1) throw Error("rete b");
      return {status:"WORKING"};
    };
    scheduleRecovery("alpha");
  `);
  f.tick(); await flush();
  f.run('state.session = "alpha/b"; refreshSession();'); await flush();
  f.run('releaseA({status:"WORKING"});'); await flush();
  assert.equal(f.run('recovery.size'), 1);
  assert.equal(f.timers.size, 1);
  f.tick(); await flush();
  assert.equal(f.run('bCalls'), 2);
  assert.equal(f.run('recovery.size'), 0);
});

test("session.status durante Status STOPPED accoda una lettura WORKING e carica chat", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha"]; renderAccounts = () => {};
    showPair = () => {}; hidePair = () => {};
    let calls = 0, releaseOld, chatsLoaded = 0;
    api.ProfileSessions = async () => [];
    api.Status = async () => ++calls === 1 ? await new Promise(resolve => { releaseOld = resolve; }) : {status:"WORKING"};
    loadChats = () => { chatsLoaded++; };
    refreshSession();
    onEvent("session.status", "alpha/default", {status:"WORKING"});
  `);
  assert.equal(f.run('calls'), 1);
  f.run('releaseOld({status:"STOPPED"});'); await flush();
  assert.equal(f.run('calls'), 2);
  assert.equal(f.run('chatsLoaded'), 1);
  assert.match(f.run('$("statusbar").textContent'), /WORKING/);
});

test("errore invio rimane visibile insieme alla disconnessione", () => {
  const f = fixture();
  f.run('onConnection("disconnected: mock", "alpha"); fail("invio", "messaggio non inviato");');
  const text = f.run('$("statusbar").textContent');
  assert.match(text, /Riconnessione automatica/);
  assert.match(text, /invio: messaggio non inviato/);
});

test("recupero ultimo profilo secondario ripristina lo stato selezionato", async () => {
  const f = fixture();
  f.run(`
    state.profiles = ["alpha", "beta"]; state.ready = true;
    state.down.beta = "offline";
    renderAccounts = () => {}; showPair = () => {}; hidePair = () => {}; loadChats = () => {};
    api.ProfileSessions = async () => [];
    api.Status = async () => ({status:"WORKING"});
    setStatus("⚠ non risponde: beta"); scheduleRecovery("beta");
  `);
  f.tick(); await flush();
  assert.match(f.run('$("statusbar").textContent'), /WORKING/);
  assert.doesNotMatch(f.run('$("statusbar").textContent'), /non risponde/);
});

 test("live new chat enriches metadata without losing a newer preview or order", async () => {
 const f = fixture();
 f.run(`state.chats = [{id:"old@c.us"}]; let finishSummary; api.Chats = () => new Promise(resolve => { finishSummary = resolve; }); bumpChat({id:"m1",from:"new@c.us",body:"first"}); bumpChat({id:"m2",from:"new@c.us",body:"newer"}); finishSummary([{id:"new@c.us",name:"New",picture:"data:image/png;base64,photo",lastMessage:{body:"stale"}}]);`);
 await flush();
 assert.equal(f.run('state.chats[0].picture'), 'data:image/png;base64,photo');
 assert.equal(f.run('state.chats[0].lastMessage.body'), 'newer');
 assert.equal(f.run('state.chats.length'), 2);
 });
 test("new chat metadata ignores a response after account reset", async () => {
 const f = fixture();
 f.run(`let finishSummary; api.Chats = () => new Promise(resolve => { finishSummary = resolve; }); bumpChat({from:"new@c.us"}); resetConvo(); state.chats=[{id:"new@c.us",picture:"other"}]; finishSummary([{id:"new@c.us",picture:"old"}]);`);
 await flush();
 assert.equal(f.run('state.chats[0].picture'), 'other');
 });

test("subscribe skips missing and blank chat IDs while keeping valid contacts", () => {
  const f = fixture();
  f.run('["", undefined, null, "  ", "123@c.us"].forEach(subscribeTyping);');
  assert.deepEqual(f.calls, [["alpha/default", "123@c.us"]]);
  assert.equal(f.run("state.subscribed.size"), 1);
});

test("incoming message reaches the open chat once even with both event names", () => {
  const f = fixture();
  f.run(`
    state.current = "123@c.us";
    const shown = [];
    appendMsg = m => shown.push(m.body);
    api.MarkSeen = async () => {};
    state.chats = [{id:state.current}];
    const reply = {id:"r1", from:state.current, body:"ciao", fromMe:false};
    onEvent("message", state.session, reply);
  `);
  assert.equal(f.run("shown.join()"), "ciao");
  f.run('onEvent("message.any", state.session, reply)');
  assert.equal(f.run("shown.length"), 1);
});

test("incoming messages recover failed typing only for the open chat", async () => {
  let attempts = 0;
  const f = fixture(async () => { if (++attempts <= 2) throw Error("temporary"); });
  f.run(`
    state.current = "123@c.us";
    state.chats = [{id:state.current}, {id:"456@c.us"}];
    appendMsg = () => {};
    api.MarkSeen = async () => {};
    const receive = (id, from) => onEvent("message", state.session, {id, from, body:"ciao"});
    subscribeTyping(state.current);
  `);
  await flush();
  f.tick();
  await flush();
  f.run('receive("a", "456@c.us")');
  assert.equal(attempts, 2);
  f.run('receive("b", state.current); receive("c", state.current)');
  assert.equal(attempts, 3);
  assert.deepEqual(f.calls[2], ["alpha/default", "123@c.us"]);
});
