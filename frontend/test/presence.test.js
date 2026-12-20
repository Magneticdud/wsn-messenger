"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const path = require("node:path");

function fixture() {
  const calls = [];
  const elements = new Map();
  const element = () => ({ value: "", textContent: "", children: [], classList: { add() {}, remove() {}, toggle() {} }, replaceChildren() {} });
  const context = vm.createContext({
    window: {
      go: { main: { App: { SubscribePresence: async (...args) => { calls.push(args); } } } },
      WsnLogic: require("../dist/logic.js"),
      matchMedia: () => ({ matches: false }), addEventListener() {},
    },
    document: { getElementById(id) { if (!elements.has(id)) elements.set(id, element()); return elements.get(id); } },
    console, setTimeout, clearTimeout,
  });
  vm.runInContext(fs.readFileSync(path.join(__dirname, "../dist/app.js"), "utf8"), context);
  vm.runInContext('renderChats = () => {}; stopTyping = () => {}; state.session = "alpha/default";', context);
  return { calls, run: source => vm.runInContext(source, context) };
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
