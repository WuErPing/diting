"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");

test("a saved segment refreshes calendar days so a new date appears immediately", () => {
  const app = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
  const listener = app.match(/eventSource\.addEventListener\("segment", \(\) => \{([\s\S]*?)\}\);/);

  assert.ok(listener, "segment event listener exists");
  assert.match(listener[1], /\bloadDays\(\);/);
});
