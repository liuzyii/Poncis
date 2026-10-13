import { expect, it } from "vitest";
import { emptyBrowserDrafts, readBrowserDrafts, writeBrowserDrafts, removeBrowserDrafts } from "./draft-persistence";

it("copies the latest account workspace into an independent tab without sharing writes", async () => {
  const first = emptyBrowserDrafts(); first.drafts.source = { content: "第一页\n草稿", baseVersion: 8 };
  await writeBrowserDrafts("alice", "tab-one", emptyBrowserDrafts(), first);
  expect(await readBrowserDrafts("bob", "tab-one")).toEqual(emptyBrowserDrafts());
  const copied = await readBrowserDrafts("alice", "tab-two"); expect(copied).toEqual(first);
  await writeBrowserDrafts("alice", "tab-two", emptyBrowserDrafts(), copied);
  const second = structuredClone(copied); second.drafts.source.content = "另一个标签页的输入";
  await writeBrowserDrafts("alice", "tab-two", copied, second);
  expect((await readBrowserDrafts("alice", "tab-one")).drafts.source.content).toBe("第一页\n草稿");
  expect((await readBrowserDrafts("alice", "tab-two")).drafts.source.content).toBe("另一个标签页的输入");
});

it("commits changed records and preserves an explicitly empty workspace instead of reviving another tab", async () => {
  const data = emptyBrowserDrafts(); data.drafts.a = { content: "A", baseVersion: 1 }; data.drafts.b = { content: "B", baseVersion: 2 };
  await writeBrowserDrafts("alice", "first", emptyBrowserDrafts(), data);
  const next = structuredClone(data); delete next.drafts.a;
  await writeBrowserDrafts("alice", "first", data, next);
  expect((await readBrowserDrafts("alice", "first")).drafts).toEqual({ b: data.drafts.b });
  await writeBrowserDrafts("alice", "second", emptyBrowserDrafts(), data);
  await removeBrowserDrafts("alice", "first");
  expect(await readBrowserDrafts("alice", "first")).toEqual(emptyBrowserDrafts());
});

it.each([
  { password: "do-not-store" }, { accessToken: "do-not-store" },
  { image: new File(["private"], "upload.png", { type: "image/png" }) },
  { preview: "https://example.test/image?x-oss-signature=private" },
])("rejects sensitive or temporary form payloads without partially writing them: %o", async value => {
  const data = emptyBrowserDrafts(); data.formDrafts.form = { value, baseline: {}, revision: 1 };
  await expect(writeBrowserDrafts("alice", "tab", emptyBrowserDrafts(), data)).rejects.toThrow();
  expect(await readBrowserDrafts("alice", "tab")).toEqual(emptyBrowserDrafts());
});

it("preserves editable text containing signed-looking URLs instead of treating it as an access link", async () => {
  const content = "https://example.test/help?token=example&signature=literal-text";
  const data = emptyBrowserDrafts();
  data.drafts.source = { content, baseVersion: 1 };
  data.formDrafts.note = { value: { content, description: content }, baseline: { content: "" }, revision: 1 };
  data.termDrafts.terms = {
    key: "terms", userId: "alice", teamId: "team", projectId: "project", fileId: "page", versionId: "version", baseId: "bank",
    proposals: [{ source: "链接", target: content, tip: content }],
    receipt: { base_id: "bank", proposals: [], existed: 0, conflicts: [], filtered: 0, cached: false },
  };
  await writeBrowserDrafts("alice", "tab", emptyBrowserDrafts(), data);
  expect(await readBrowserDrafts("alice", "tab")).toEqual(data);
});
