"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { voicePresentation } = require("./voice-state.js");
const { createI18n } = require("./i18n.js");

const now = Date.parse("2026-12-23T03:10:10Z");
const running = { state: "RUNNING", lastInputAt: new Date(now - 200).toISOString() };

test("voice indicator and capture button share a compact masthead block", () => {
  const index = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
  const app = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
  const panel = index.match(/<section class="listener-panel"[^>]*>([\s\S]*?)<\/section>/);
  assert.ok(panel);
  assert.match(panel[1], /id="voiceState"/);
  assert.match(panel[1], /data-i18n="voice.capturing"/);
  assert.match(panel[1], /<button class="icon-button listener-toggle" id="toggleButton"/);
  assert.match(panel[1], /data-i18n-aria-label="action.startListening"/);
  assert.match(panel[1], /<svg[^>]*aria-hidden="true"/);
  assert.doesNotMatch(panel[1], /id="(?:statusDot|stateLabel|listenerTitle|stateHint)"/);
  assert.doesNotMatch(app, /elements\.(?:stateLabel|listenerTitle|stateHint)/);
  assert.doesNotMatch(app, /toggleButton\.textContent/);
});

test("voice indicator stays hidden whenever capture is not running", () => {
  for (const state of ["STOPPED", "STOPPING"]) {
    for (const speaking of [false, true]) {
      assert.deepEqual(voicePresentation({ ...running, state }, speaking, now), { hidden: true, mode: "idle", labelKey: null });
    }
  }
});

test("running capture waits for speech with a quiet animation", () => {
  assert.deepEqual(voicePresentation(running, false, now), {
    hidden: false,
    mode: "waiting",
    labelKey: "voice.waiting",
  });
});

test("interim speech switches the brand indicator to the speaking animation", () => {
  assert.deepEqual(voicePresentation(running, true, now), {
    hidden: false,
    mode: "speaking",
    labelKey: "voice.speaking",
  });
});

test("a microphone outage overrides stale speech until input resumes", () => {
  for (const speaking of [false, true]) {
    assert.deepEqual(voicePresentation({ ...running, reconnecting: true }, speaking, now), {
      hidden: false,
      mode: "reconnecting",
      labelKey: "voice.reconnecting",
    });
  }
  assert.equal(voicePresentation(running, false, now).mode, "waiting");
  assert.equal(voicePresentation({ state: "STOPPED", reconnecting: true }, true, now).hidden, true);
});

test("capture needs recent audio even when the server reports RUNNING", () => {
  for (const lastInputAt of [undefined, null, "invalid", new Date(now - 3000).toISOString(), new Date(now + 1).toISOString()]) {
    const presentation = voicePresentation({ ...running, lastInputAt }, true, now);
    assert.equal(presentation.mode, "checking");
    assert.equal(presentation.labelKey, "voice.checking");
  }
  assert.equal(voicePresentation(running, false, now + 2800).mode, "checking");
});

test("capture health has a distinct label from speech and connection status", () => {
  const i18n = createI18n({ storage: null, languages: ["zh-CN"] });
  assert.equal(i18n.t("voice.capturing"), "麦克风采集正常");
  assert.equal(i18n.t("voice.checking"), "正在确认麦克风状态…");
  i18n.setLocale("en");
  assert.equal(i18n.t("voice.capturing"), "Mic input active");
  assert.equal(i18n.t("voice.checking"), "Checking mic input…");
});
