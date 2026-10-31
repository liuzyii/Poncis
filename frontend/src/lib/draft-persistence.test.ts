import { expect, it } from "vitest";
import { emptyBrowserDrafts, readBrowserDrafts, writeBrowserDrafts } from "./draft-persistence";

it("copies the latest account workspace into an independent tab without sharing writes", async () => {
  const first = emptyBrowserDrafts(); first.drafts.source = { content: "第一页\n草稿" };
  await writeBrowserDrafts("alice", "tab-one", emptyBrowserDrafts(), first);
  expect(await readBrowserDrafts("bob", "tab-one")).toEqual(emptyBrowserDrafts());
  const copied = await readBrowserDrafts("alice", "tab-two"); expect(copied).toEqual(first);
  await writeBrowserDrafts("alice", "tab-two", emptyBrowserDrafts(), copied);
  const second = structuredClone(copied); second.drafts.source.content = "另一个标签页的输入";
  await writeBrowserDrafts("alice", "tab-two", copied, second);
  expect((await readBrowserDrafts("alice", "tab-one")).drafts.source.content).toBe("第一页\n草稿");
  expect((await readBrowserDrafts("alice", "tab-two")).drafts.source.content).toBe("另一个标签页的输入");
});

it("commits changed records and removes deleted ones", async () => {
  const data = emptyBrowserDrafts(); data.drafts.a = { content: "A" }; data.drafts.b = { content: "B" };
  await writeBrowserDrafts("alice", "first", emptyBrowserDrafts(), data);
  const next = structuredClone(data); delete next.drafts.a;
  await writeBrowserDrafts("alice", "first", data, next);
  expect((await readBrowserDrafts("alice", "first")).drafts).toEqual({ b: data.drafts.b });
});

it("preserves rejected result receipts across reloads without marking them received", async () => {
  const data = emptyBrowserDrafts();
  data.receivedResults["alice:team:analysis:task:generation"] = { received: false, reason: "stale_input" };
  await writeBrowserDrafts("alice", "rejected-delivery", emptyBrowserDrafts(), data);
  expect((await readBrowserDrafts("alice", "rejected-delivery")).receivedResults).toEqual(data.receivedResults);
});

it.each([
  { password: "do-not-store" }, { accessToken: "do-not-store" },
  { image: new File(["private"], "upload.png", { type: "image/png" }) },
  { preview: "https://example.test/image?x-oss-signature=private" },
])("rejects sensitive or temporary form payloads without partially writing them: %o", async value => {
  const data = emptyBrowserDrafts(); data.formDrafts.form = { value, baseline: {} };
  await expect(writeBrowserDrafts("alice", "tab", emptyBrowserDrafts(), data)).rejects.toThrow();
  expect(await readBrowserDrafts("alice", "tab")).toEqual(emptyBrowserDrafts());
});

it("preserves editable text containing signed-looking URLs instead of treating it as an access link", async () => {
  const content = "https://example.test/help?token=example&signature=literal-text";
  const data = emptyBrowserDrafts();
  data.drafts.source = { content };
  data.formDrafts.note = { value: { content, description: content }, baseline: { content: "" } };
  data.termDrafts.terms = {
    key: "terms", userId: "alice", teamId: "team", projectId: "project", baseId: "bank",
    proposals: [{ source: "链接", target: content, tip: content }],
  };
  await writeBrowserDrafts("alice", "tab", emptyBrowserDrafts(), data);
  expect(await readBrowserDrafts("alice", "tab")).toEqual(data);
});

it("filters obsolete source ordering on recovery without dropping current text, proofs or term drafts", async () => {
  const data = emptyBrowserDrafts();
  data.drafts = {
    "original:old-new:alice": { content: "旧新条目", newSource: { id: "old-new", order_key: 2 } } as unknown as typeof data.drafts[string],
    "original:old-change:alice": { content: "旧排序", sourceChanges: { order_key: 2 } } as unknown as typeof data.drafts[string],
    "original:missing:alice": { content: "无序号", newSource: { id: "missing" } } as unknown as typeof data.drafts[string],
    "original:current:alice": { content: "原文", sourceChanges: { order: 2 } },
    "original:plain:alice": { content: "普通原文" },
    "translation:alice": { content: "译文" }, "proof:source:alice": { content: "校对" },
  };
  data.termDrafts.terms = { key: "terms", userId: "alice", teamId: "team", projectId: "project", baseId: "base", proposals: [{ source: "人物", target: "人物", tip: "说明" }] };
  await writeBrowserDrafts("alice", "order-boundary", emptyBrowserDrafts(), data);
  const recovered = await readBrowserDrafts("alice", "order-boundary");
  expect(Object.keys(recovered.drafts).sort()).toEqual(["original:current:alice", "original:plain:alice", "translation:alice", "proof:source:alice"].sort());
  expect(recovered.drafts["original:current:alice"]).toEqual(data.drafts["original:current:alice"]);
  expect(recovered.termDrafts).toEqual(data.termDrafts);
});
