"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

function fixture(subscribe = async () => {}) {
  const timers = new Map();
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
    console, setTimeout(fn) { const id = ++timerID; timers.set(id, fn); return id; }, clearTimeout(id) { timers.delete(id); },
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "../dist/app.js"), "utf8"), context);
  vm.runInContext('renderChats = () => {}; stopTyping = () => {}; state.session = "alpha/default";', context);
  return { calls, timers, tick() { const pending = [...timers.values()]; timers.clear(); pending.forEach(fn => fn()); }, run: source => vm.runInContext(source, context) };
}

test("subscribe: contacts only, once per account, renewed after account reset", () => {
  const f = fixture();
  f.run('state.chats = [{id:"123@c.us"}, {id:"group@g.us"}]; subscribeContacts(); subscribeContacts();');
  assert.deepEqual(f.calls, [["alpha/default", "123@c.us"]]);
  f.run('resetConvo(); state.session = "beta/default"; state.chats = [{id:"123@c.us"}]; subscribeContacts();');
  assert.deepEqual(f.calls, [["alpha/default", "123@c.us"], ["beta/default", "123@c.us"]]);
});

test("presence.update: online/typing/recording and offline, ignoring other accounts and groups", () => {
  const f = fixture();
  for (const presence of ["online", "typing", "recording"]) {
    f.run(`onEvent("presence.update", "alpha/default", {id:"123@c.us", presences:[{lastKnownPresence:"${presence}"}]});`);
    assert.equal(f.run('state.presences.get("123@c.us")'), true);
  }
  f.run('onEvent("presence.update", "beta/default", {id:"123@c.us", presences:[{lastKnownPresence:"offline"}]});');
  assert.equal(f.run('state.presences.get("123@c.us")'), true);
  f.run('onEvent("presence.update", "alpha/default", {id:"123@c.us", presences:[{lastKnownPresence:"offline"}]});');
  assert.equal(f.run('state.presences.get("123@c.us")'), false);
  f.run('onEvent("presence.update", "alpha/default", {id:"group@g.us", presences:[{lastKnownPresence:"online"}]});');
  assert.equal(f.run('state.presences.has("group@g.us")'), false);
  f.run('resetConvo();');
  assert.equal(f.run('state.presences.size'), 0);
});

const flush = () => new Promise(resolve => setImmediate(resolve));

test("subscribe retries a transient failure once without incoming messages", async () => {
  let attempts = 0;
  const f = fixture(async () => { if (++attempts === 1) throw Error("temporary"); });
  f.run('state.chats = [{id:"123@c.us"}]; subscribeContacts();');
  await flush();
  assert.equal(f.timers.size, 1);
  f.tick();
  await flush();
  assert.equal(attempts, 2);
  assert.equal(f.timers.size, 0);
});

test("subscribe retry is bounded and cancelled by account reset", async () => {
  const f = fixture(async () => { throw Error("temporary"); });
  f.run('state.chats = [{id:"123@c.us"}]; subscribeContacts();');
  await flush();
  f.tick();
  await flush();
  assert.equal(f.calls.length, 2);
  assert.equal(f.timers.size, 0);
  f.run('subscribeContacts();');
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
