"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { createI18n, detectLocale, messages } = require("./i18n.js");

test("detectLocale defaults to English", () => {
  assert.equal(detectLocale([]), "en");
  assert.equal(detectLocale(["fr-FR", "en-US"]), "en");
  assert.equal(detectLocale(undefined), "en");
});

test("detectLocale selects Chinese for any preferred Chinese locale", () => {
  assert.equal(detectLocale(["zh-CN"]), "zh");
  assert.equal(detectLocale(["en-US", "zh-Hant-TW"]), "zh");
});

test("saved manual choice overrides browser languages", () => {
  const values = new Map([["diting.locale", "en"]]);
  const storage = {
    getItem: (key) => values.get(key) || null,
    setItem: (key, value) => values.set(key, value),
  };
  const i18n = createI18n({ storage, languages: ["zh-CN"] });
  assert.equal(i18n.locale, "en");
  i18n.setLocale("zh");
  assert.equal(i18n.locale, "zh");
  assert.equal(values.get("diting.locale"), "zh");
});

test("invalid saved choice falls back to automatic detection", () => {
  const storage = { getItem: () => "invalid", setItem: () => {} };
  assert.equal(createI18n({ storage, languages: ["zh-HK"] }).locale, "zh");
  assert.equal(createI18n({ storage, languages: ["en-GB"] }).locale, "en");
});

test("translation falls back to English and interpolates values", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("preview.recent", { limit: 500 }), "Last 500 records · Model topics");
  i18n.setLocale("zh");
  assert.equal(i18n.t("preview.recent", { limit: 500 }), "最近 500 条 · 模型议题");
  assert.equal(i18n.t("missing.key"), "missing.key");
});

test("API errors use translated stable error codes", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.apiError({ code: "INVALID_JSON", message: "请求内容不是有效 JSON" }), "The request body is not valid JSON");
  assert.equal(i18n.apiError({ message: "details" }), "details");
  assert.equal(i18n.apiError(null), "Local service request failed");
});

test("stable speaker labels are localized without changing their identity", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.speakerLabel("说话人12"), "Speaker 12");
  assert.equal(i18n.speakerLabel("Andy"), "Andy");
  i18n.setLocale("zh");
  assert.equal(i18n.speakerLabel("说话人12"), "说话人12");
});

test("daily meeting minutes have localized actions and errors", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("minutes.generate"), "Generate meeting minutes");
  assert.equal(i18n.t("minutes.generating"), "Generating meeting minutes…");
  assert.match(i18n.t("minutes.working"), /close this window/);
  assert.equal(i18n.t("minutes.closeBackground"), "Close and keep generating");
  assert.equal(i18n.t("minutes.download"), "Download Markdown");
  assert.equal(i18n.apiError({ code: "DAY_NOT_FOUND" }), "No transcripts are available for this day");
  i18n.setLocale("zh");
  assert.equal(i18n.t("minutes.generate"), "生成会议纪要");
  assert.match(i18n.t("minutes.working"), /关闭此窗口，生成会继续/);
  assert.equal(i18n.t("minutes.closeBackground"), "关闭窗口，继续生成");
  assert.equal(i18n.apiError({ code: "DAY_SUMMARY_FAILED" }), "会议纪要生成失败，请检查模型设置和网络");
});

test("daily topic classification replaces the legacy split action", () => {
  const index = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
  const app = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
  assert.match(index, /id="calendarTopicsButton"/);
  assert.doesNotMatch(index, /id="splitParagraphsButton"/);
  assert.doesNotMatch(app, /splitParagraphsButton|splittingPreview/);

  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("topics.classify"), "Classify topics");
  assert.equal(i18n.t("topics.classifying"), "Classifying topics…");
  assert.equal(i18n.apiError({ code: "DAY_TOPICS_FAILED" }), "Topic classification failed. Check the model settings and network");
  i18n.setLocale("zh");
  assert.equal(i18n.t("topics.classify"), "主题分类");
  assert.equal(i18n.t("topics.classifying"), "正在主题分类…");
  assert.equal(i18n.apiError({ code: "DAY_TOPICS_FAILED" }), "主题分类失败，请检查模型设置和网络");
});

test("unified configuration page has localized content and save feedback", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("action.config"), "Configuration");
  assert.equal(i18n.t("settings.pageTitle"), "Configuration");
  assert.equal(i18n.t("settings.saved"), "Model and recognition settings saved");
  assert.equal(i18n.t("lexicon.saved"), "Lexicon saved");
  i18n.setLocale("zh");
  assert.equal(i18n.t("action.config"), "配置");
  assert.equal(i18n.t("settings.saved"), "模型与识别设置已保存");
});

test("settings page configures topic and meeting-minutes models independently", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("settings.modelLabel"), "Topic analysis model");
  assert.equal(i18n.t("settings.minutesModelLabel"), "Meeting-minutes model");
  i18n.setLocale("zh");
  assert.equal(i18n.t("settings.modelLabel"), "议题分析模型");
  assert.equal(i18n.t("settings.minutesModelLabel"), "会议纪要模型");

  const html = fs.readFileSync(path.join(__dirname, "settings.html"), "utf8");
  const script = fs.readFileSync(path.join(__dirname, "settings.js"), "utf8");
  assert.match(html, /id="settingsModel"/);
  assert.match(html, /id="settingsMinutesModel"/);
  assert.match(html, /data-i18n="settings.minutesModelLabel"/);
  assert.match(script, /minutesModel,/);
});

test("record deletion explains its effect on the merged transcript", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("records.delete"), "Delete");
  assert.match(i18n.t("records.deleteHint"), /merged transcript/);
  assert.equal(i18n.apiError({ code: "SEGMENT_DELETE_FAILED" }), "Failed to delete the record");
  i18n.setLocale("zh");
  assert.equal(i18n.t("records.delete"), "删除");
  assert.match(i18n.t("records.deleteHint"), /合并文稿/);
});

test("batch record selection and deletion are localized", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("records.selectAll"), "Select all");
  assert.equal(i18n.t("records.selectedCount", { count: 3 }), "3 selected");
  assert.equal(i18n.t("records.deleteSelected"), "Delete selected");
  assert.equal(i18n.t("records.deleteSelectedTitle", { count: 3 }), "Delete 3 records?");
  assert.equal(i18n.t("records.deleteSelectedDescription", { count: 3 }), "The 3 selected records will be deleted.");
  assert.equal(i18n.t("records.selectLabel", { time: "11/06 14:00:00" }), "Select record from 11/06 14:00:00");
  i18n.setLocale("zh");
  assert.equal(i18n.t("records.selectAll"), "全选");
  assert.equal(i18n.t("records.selectedCount", { count: 3 }), "已选 3 条");
  assert.equal(i18n.t("records.deleteSelected"), "删除所选");
  assert.equal(i18n.t("records.deleteSelectedTitle", { count: 3 }), "删除这 3 条记录？");
});

test("voiceprint configuration explains samples and speaker changes in both locales", () => {
  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("voiceprints.title"), "Voiceprint speakers");
  assert.equal(i18n.t("voiceprints.sample"), "Sample sentence");
  assert.equal(i18n.t("voiceprints.saved"), "Speaker settings saved");
  i18n.setLocale("zh");
  assert.equal(i18n.t("voiceprints.title"), "声纹与说话人");
  assert.equal(i18n.t("voiceprints.sample"), "样板句子");
  assert.equal(i18n.t("voiceprints.saved"), "说话人设置已保存");
});

test("long transcript previews have a localized jump-to-bottom control", () => {
  const index = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
  const app = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
  assert.match(index, /id="jumpBottomButton"[^>]*data-i18n="preview.jumpBottom"[^>]*hidden/);
  assert.match(app, /markdownScroll\.addEventListener\("scroll", updateJumpBottomVisibility/);
  assert.match(app, /jumpBottomButton\.addEventListener\("click"/);

  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("preview.jumpBottom"), "Jump to Bottom");
  i18n.setLocale("zh");
  assert.equal(i18n.t("preview.jumpBottom"), "跳到底部");
});

test("filler-only transcript filtering has an accessible localized toggle", () => {
  const index = fs.readFileSync(path.join(__dirname, "index.html"), "utf8");
  assert.match(index, /id="toggleFillersButton"[^>]*aria-pressed="false"/);

  const i18n = createI18n({ storage: null, languages: ["en-US"] });
  assert.equal(i18n.t("preview.showFillers"), "Show filler utterances");
  assert.equal(i18n.t("preview.hideFillers"), "Hide filler utterances");
  i18n.setLocale("zh");
  assert.equal(i18n.t("preview.showFillers"), "显示语气词");
  assert.equal(i18n.t("preview.hideFillers"), "隐藏语气词");
});

test("both locales define exactly the same translation keys", () => {
  assert.deepEqual(Object.keys(messages.zh).sort(), Object.keys(messages.en).sort());
});

test("every static and dynamic translation reference is defined", () => {
  const files = ["index.html", "records.html", "settings.html", "speakers.html", "app.js", "records.js", "settings.js", "speakers.js"];
  const references = new Set();
  for (const file of files) {
    const source = fs.readFileSync(path.join(__dirname, file), "utf8");
    for (const match of source.matchAll(/data-i18n(?:-[\w-]+)?="([^"]+)"/g)) references.add(match[1]);
    for (const match of source.matchAll(/\bt\("([^"]+)"/g)) references.add(match[1]);
  }
  const missing = [...references].filter((key) => !Object.hasOwn(messages.en, key));
  assert.deepEqual(missing, []);
});
