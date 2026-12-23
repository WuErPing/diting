"use strict";

(function initVoiceStateModule(root, factory) {
  const moduleApi = factory();
  if (typeof module === "object" && module.exports) {
    module.exports = moduleApi;
    return;
  }
  root.DitingVoiceState = moduleApi;
})(typeof globalThis !== "undefined" ? globalThis : this, function createModule() {
  function voicePresentation(status, speaking, now = Date.now()) {
    if (status.state !== "RUNNING") {
      return { hidden: true, mode: "idle", labelKey: null };
    }
    if (status.reconnecting) {
      return { hidden: false, mode: "reconnecting", labelKey: "voice.reconnecting" };
    }
    const age = now - Date.parse(status.lastInputAt);
    if (!Number.isFinite(age) || age < 0 || age >= 3000) {
      return { hidden: false, mode: "checking", labelKey: "voice.checking" };
    }
    return {
      hidden: false,
      mode: speaking ? "speaking" : "waiting",
      labelKey: speaking ? "voice.speaking" : "voice.waiting",
    };
  }

  return { voicePresentation };
});
