import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { api } from "./api";
import { saveSourceDraft, saveTranslationDraft } from "./editing-drafts";
import { draftKey, sourceDraftKey, useWorkspace } from "./store";
import type { Source, Translation, User } from "./types";
import { maxContentCharacters } from "./text";

vi.mock("./api", () => ({ api: vi.fn() }));
const request = vi.mocked(api);
const actor: User = { id: "member", name: "成员", email: "member@example.test",
  admin: false, disabled: false, is_placeholder: false };
const source: Source = { id: "source", file_version_id: "page-version", content: "原文", order_key: 10,
  x: 0.3, y: 0.4, position_type: "inside", requirement: "required",
  archived: false, version: 1, text_version: 1 };
const translation: Translation = { id: "translation", source_id: source.id, target_id: "target",
  content: "译文", version: 2, contributor_id: actor.id, source_text_version: 1,
  selected: false, updated_at: null };
const originalKey = sourceDraftKey(source.id, actor.id),
  translatedKey = draftKey(source.id, "target", actor.id);

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(complete => { resolve = complete; });
  return { promise, resolve };
}

beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(actor);
  request.mockReset();
});
afterEach(() => useWorkspace.getState().reset());

it.each(["original", "translation"])("rejects an oversized %s before any request while keeping the entire draft", async kind => {
  const key = kind === "original" ? originalKey : translatedKey,
    draft = { content: "𠮷".repeat(maxContentCharacters + 1), baseVersion: 1 };
  useWorkspace.getState().setDraft(key, draft);
  const saving = kind === "original" ? saveSourceDraft(new QueryClient(), source, actor.id)
    : saveTranslationDraft(new QueryClient(), source, "target", actor.id, translation);
  await expect(saving).rejects.toThrow("当前有 1,001 个");
  expect(request).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[key]).toEqual(draft);
});

it("shares a source receipt between page and individual saves, preserving edits made in flight", async () => {
  const client = new QueryClient(), sent = deferred<Source>();
  request.mockReturnValue(sent.promise);
  useWorkspace.getState().setDraft(originalKey, {
    content: "提交的原文", baseVersion: 1,
    sourceChanges: { position_type: "outside" }, sourceOrderInput: "5",
  });
  const first = saveSourceDraft(client, source, actor.id),
    second = saveSourceDraft(client, source, actor.id);
  expect(first).toBe(second);
  expect(request).toHaveBeenCalledOnce();
  expect(request).toHaveBeenCalledWith("/sources/source", {
    method: "PATCH",
    body: { expected_version: 1, content: "提交的原文", position_type: "outside", order_key: 5 },
  });
  useWorkspace.getState().setDraft(originalKey, {
    content: "继续编辑的原文", baseVersion: 1,
    sourceChanges: { position_type: "inside" }, sourceOrderInput: "7",
  });
  sent.resolve({ ...source, content: "提交的原文", position_type: "outside", order_key: 5, version: 2 });
  await first;
  expect(useWorkspace.getState().drafts[originalKey]).toEqual({
    content: "继续编辑的原文", baseVersion: 2,
    sourceChanges: { position_type: "inside" }, sourceOrderInput: "7",
  });
});

it("sends an explicitly entered logical position even when it equals the old raw order key", async () => {
  useWorkspace.getState().setDraft(originalKey, { content: source.content, baseVersion: 1, sourceOrderInput: "10" });
  request.mockResolvedValue({ ...source, version: 2 });
  await saveSourceDraft(new QueryClient(), source, actor.id);
  expect(request.mock.calls[0][1]?.body).toEqual({ expected_version: 1, content: source.content, order_key: 10 });
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
});

it("does not borrow a later live revision to submit the text from an older frozen snapshot", async () => {
  const snapshot = { content: "旧点击的原文", baseVersion: 1 }, live = { content: "后来已更新的草稿", baseVersion: 2 };
  useWorkspace.getState().setDraft(originalKey, live);
  request.mockRejectedValue(new Error("原文版本已变化"));
  await expect(saveSourceDraft(new QueryClient(), { ...source, version: 2 }, actor.id, undefined, undefined, snapshot)).rejects.toThrow("原文版本已变化");
  expect(request).toHaveBeenCalledWith("/sources/source", { method: "PATCH", body: { expected_version: 1, content: snapshot.content } });
  expect(useWorkspace.getState().drafts[originalKey]).toEqual(live);
});

it.each(["", "0", "-1", "1.5", "not-a-number"])("keeps invalid raw source order %j without sending it", async raw => {
  const draft = { content: "原文草稿", baseVersion: 1, sourceOrderInput: raw };
  useWorkspace.getState().setDraft(originalKey, draft);
  await expect(saveSourceDraft(new QueryClient(), source, actor.id)).rejects.toThrow("条目顺序需为正整数");
  expect(request).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[originalKey]).toEqual(draft);
});

it("keeps a failed source draft intact and permits retry", async () => {
  const client = new QueryClient(), draft = { content: "原文草稿", baseVersion: 1 };
  useWorkspace.getState().setDraft(originalKey, draft);
  request.mockRejectedValueOnce(new Error("网络断开"));
  await expect(saveSourceDraft(client, source, actor.id)).rejects.toThrow("网络断开");
  expect(useWorkspace.getState().drafts[originalKey]).toEqual(draft);
  request.mockResolvedValue({ ...source, content: draft.content, version: 2 });
  await saveSourceDraft(client, source, actor.id);
  expect(request).toHaveBeenCalledTimes(2);
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
});

it("applies the original receipt before a subsequent page refresh completes", async () => {
  const updated = { ...source, content: "提交的原文", version: 2 },
    callback = deferred<void>(), draft = { content: updated.content, baseVersion: 1 };
  useWorkspace.getState().setDraft(originalKey, draft);
  request.mockResolvedValue(updated);
  const client = new QueryClient();
  client.setQueryData(["file", "page"], { sources: [source] });
  const onSaved = vi.fn(() => callback.promise), saving = saveSourceDraft(client, source, actor.id, undefined, onSaved);
  await vi.waitFor(() => expect(onSaved).toHaveBeenCalledWith(updated));
  expect(client.getQueryData<{ sources: Source[] }>(["file", "page"])?.sources[0]).toEqual(updated);
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
  callback.resolve();
  await saving;
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
});

it("ignores source draft merging when the account changes while the page receipt callback refreshes", async () => {
  const callback = deferred<void>();
  useWorkspace.getState().setDraft(originalKey, { content: "旧账号提交", baseVersion: 1 });
  request.mockResolvedValue({ ...source, content: "旧账号提交", version: 2 });
  const onSaved = vi.fn(() => callback.promise),
    saving = saveSourceDraft(new QueryClient(), source, actor.id, undefined, onSaved);
  await vi.waitFor(() => expect(onSaved).toHaveBeenCalled());
  useWorkspace.getState().setUser({ ...actor, id: "other" });
  const nextKey = sourceDraftKey(source.id, "other"), nextDraft = { content: "新账号草稿", baseVersion: 5 };
  useWorkspace.getState().setDraft(nextKey, nextDraft);
  callback.resolve();
  await saving;
  expect(useWorkspace.getState().drafts[nextKey]).toEqual(nextDraft);
});

it("shares translation saves and preserves typing made after the sent snapshot", async () => {
  const client = new QueryClient(), sent = deferred<Translation>();
  client.setQueryData(["translations", source.id, "target"], [{ ...translation, content: "原译文", version: 1 }]);
  useWorkspace.getState().setDraft(translatedKey, { content: "提交的译文", baseVersion: 1 });
  request.mockReturnValue(sent.promise);
  const first = saveTranslationDraft(client, source, "target", actor.id),
    second = saveTranslationDraft(client, source, "target", actor.id);
  expect(first).toBe(second);
  expect(request).toHaveBeenCalledOnce();
  expect(request).toHaveBeenCalledWith("/sources/source/translation", {
    method: "PUT", body: { target_id: "target", content: "提交的译文" },
  });
  useWorkspace.getState().setDraft(translatedKey, { content: "继续编辑的译文", baseVersion: 1 });
  sent.resolve({ ...translation, content: "提交的译文" });
  await first;
  expect(client.getQueryData(["translations", source.id, "target"])).toEqual([{ ...translation, content: "提交的译文" }]);
  expect(useWorkspace.getState().drafts[translatedKey]).toEqual({ content: "继续编辑的译文", baseVersion: 2 });
});

it("saves a stale translation without a draft using the existing record's content", async () => {
  request.mockResolvedValue({ ...translation, source_text_version: 2 });
  await saveTranslationDraft(new QueryClient(), { ...source, text_version: 2 }, "target", actor.id, translation);
  expect(request.mock.calls[0][1]?.body).toEqual({ target_id: "target", content: "译文" });
});

it("retains failed translation edits without changing the shared server cache", async () => {
  const client = new QueryClient(), draft = { content: "译文草稿", baseVersion: 2 };
  client.setQueryData(["translations", source.id, "target"], [translation]);
  useWorkspace.getState().setDraft(translatedKey, draft);
  request.mockRejectedValue(new Error("服务不可用"));
  await expect(saveTranslationDraft(client, source, "target", actor.id)).rejects.toThrow("服务不可用");
  expect(useWorkspace.getState().drafts[translatedKey]).toEqual(draft);
  expect(client.getQueryData(["translations", source.id, "target"])).toEqual([translation]);
});

it("does not replace a newer shared translation with a delayed save receipt", async () => {
  const client = new QueryClient(), newer = { ...translation, content: "他人较新译文", version: 3 };
  client.setQueryData(["translations", source.id, "target"], [newer]);
  useWorkspace.getState().setDraft(translatedKey, { content: "提交的译文", baseVersion: 1 });
  request.mockResolvedValue({ ...translation, content: "提交的译文" });
  await saveTranslationDraft(client, source, "target", actor.id);
  expect(client.getQueryData(["translations", source.id, "target"])).toEqual([newer]);
});

it.each(["source", "translation"])("ignores an old account's %s receipt after switching accounts", async kind => {
  const client = new QueryClient(), sent = deferred<Source | Translation>();
  useWorkspace.getState().setDraft(originalKey, { content: "旧原文草稿", baseVersion: 1 });
  useWorkspace.getState().setDraft(translatedKey, { content: "旧译文草稿", baseVersion: 1 });
  request.mockReturnValue(sent.promise);
  const saving = kind === "source" ? saveSourceDraft(client, source, actor.id)
    : saveTranslationDraft(client, source, "target", actor.id);
  useWorkspace.getState().setUser({ ...actor, id: "other" });
  const nextKey = kind === "source" ? sourceDraftKey(source.id, "other") : draftKey(source.id, "target", "other"),
    nextDraft = { content: "新账号草稿", baseVersion: 5 };
  useWorkspace.getState().setDraft(nextKey, nextDraft);
  const nextTranslation = { ...translation, content: "新账号缓存", version: 5 };
  client.setQueryData(["translations", source.id, "target"], [nextTranslation]);
  sent.resolve(kind === "source" ? { ...source, version: 2 } : translation);
  await saving;
  expect(useWorkspace.getState().drafts[nextKey]).toEqual(nextDraft);
  expect(client.getQueryData(["translations", source.id, "target"])).toEqual([nextTranslation]);
});

it.each(["source", "translation"])("does not clear a new session's identical %s draft after an A → B → A account switch", async kind => {
  const client = new QueryClient(), sent = deferred<Source | Translation>(),
    key = kind === "source" ? originalKey : translatedKey;
  useWorkspace.getState().setDraft(key, { content: "相同的草稿文字", baseVersion: 1 });
  request.mockReturnValue(sent.promise);
  const saving = kind === "source" ? saveSourceDraft(client, source, actor.id)
    : saveTranslationDraft(client, source, "target", actor.id);
  useWorkspace.getState().setUser({ ...actor, id: "other" });
  useWorkspace.getState().setUser(actor);
  const currentDraft = { content: "相同的草稿文字", baseVersion: 5 },
    currentTranslation = { ...translation, content: "当前会话服务端译文", version: 5 };
  useWorkspace.getState().setDraft(key, currentDraft);
  client.setQueryData(["translations", source.id, "target"], [currentTranslation]);
  sent.resolve(kind === "source" ? { ...source, content: "相同的草稿文字", version: 2 }
    : { ...translation, content: "相同的草稿文字" });
  await saving;
  expect(useWorkspace.getState().drafts[key]).toEqual(currentDraft);
  expect(client.getQueryData(["translations", source.id, "target"])).toEqual([currentTranslation]);
});

it.each(["source", "translation"])("starts a fresh %s save instead of reusing the preceding session's pending promise", async kind => {
  const client = new QueryClient(), oldRequest = deferred<Source | Translation>(),
    newRequest = deferred<Source | Translation>(), key = kind === "source" ? originalKey : translatedKey;
  request.mockReturnValueOnce(oldRequest.promise).mockReturnValueOnce(newRequest.promise);
  useWorkspace.getState().setDraft(key, { content: "旧会话草稿", baseVersion: 1 });
  const save = () => kind === "source" ? saveSourceDraft(client, source, actor.id)
    : saveTranslationDraft(client, source, "target", actor.id);
  const first = save();
  useWorkspace.getState().setUser({ ...actor, id: "other" });
  useWorkspace.getState().setUser(actor);
  useWorkspace.getState().setDraft(key, { content: "新会话草稿", baseVersion: 5 });
  const second = save();
  expect(second).not.toBe(first);
  expect(request).toHaveBeenCalledTimes(2);
  newRequest.resolve(kind === "source" ? { ...source, content: "新会话草稿", version: 6 }
    : { ...translation, content: "新会话草稿", version: 6 });
  await second;
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  const latestDraft = { content: "旧会话草稿", baseVersion: 6 };
  useWorkspace.getState().setDraft(key, latestDraft);
  oldRequest.resolve(kind === "source" ? { ...source, content: "旧会话草稿", version: 2 }
    : { ...translation, content: "旧会话草稿" });
  await first;
  expect(useWorkspace.getState().drafts[key]).toEqual(latestDraft);
});
