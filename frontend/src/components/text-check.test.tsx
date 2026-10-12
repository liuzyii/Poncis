import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { FileDetail, ProjectDetail, Source, TermBase, TextCheckReport, Translation } from "../lib/types";
import { TranslationInput } from "./translation-editor";
import { TextCheckActions, TextCheckInline, TextCheckProvider, useTextCheckHighlights } from "./text-check";
import { NoticeProvider } from "./ui";

const source: Source = {
  id: "501", file_version_id: "401", order_key: 2, content: "東京へ行こう",
  x: 0.3, y: 0.4, position_type: "inside", line_break_after: null,
  requirement: "required", archived: false, text_version: 3, version: 4,
};
const separator: Source = { ...source, id: "500", order_key: 1, requirement: "separator", content: "" };
const record: Translation = {
  id: "601", source_id: "501", target_id: "301", contributor_id: "802", content: "抵達东经。",
  selected: true, source_text_version: 3, version: 6, updated_at: null,
};
const file: FileDetail = {
  file: { id: "201", project_id: "101", parent_id: null, name: "page.jpg", display_name: "page", kind: "image",
    order_key: 1, active_version_id: "401", archived: false, version: 2 },
  versions: [{ id: "401", file_id: "201", version_no: 1, previous_version_id: null, asset_id: null,
    source_set_version: 2, no_text: false, created_at: null }],
  sources: [separator, source],
};
const bank: TermBase = {
  id: "701", project_set_id: "102", source_language: "ja", target_language: "zh-TW", edit_time: "", version: 8,
};
const project: ProjectDetail = {
  project: { id: "101", team_id: "901", project_set_id: "102", name: "第一話", description: "",
    source_language: "ja", tags: [], status: "active", created_at: "", version: 1 },
  targets: [{ id: "301", project_id: "101", language_code: "zh-TW", description: "", version: 1 }],
  permissions: ["file.read", "translation.edit"],
};
const report: TextCheckReport = {
  file_id: "201", file_version_id: "401", target_id: "301", term_base_id: "701", term_base_version: 8,
  lines: [{ source_id: source.id, source_text_version: source.text_version, source: source.content,
    translation_id: record.id, translation_version: record.version,
    translation_source_text_version: record.source_text_version, target: record.content }],
  findings: [{ source_id: source.id, kind: "term", before: "东经", after: "東京", reason: "與共享術語一致", replacement: "抵達東京。" }],
  skipped: { missing: 0, blank: 0, stale: 0 }, filtered: 0, glossary_truncated: false,
};
const key = draftKey(source.id, "301", "801");
const paths = {
  check: "/api/files/201/check-text", file: "/api/files/201",
  translation: "/api/sources/501/translations?target_id=301",
  bank: "/api/project-sets/102/term-base", project: "/api/projects/101",
};
const user = { id: "801", name: "譯者", email: "translator@example.invalid", admin: false, disabled: false, is_placeholder: false };
const response = (data: unknown) => new Response(JSON.stringify(data));
type ReadChanges = { file?: FileDetail; record?: Translation[]; bank?: TermBase; project?: ProjectDetail };

beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(user);
  useWorkspace.getState().setActiveTeam("901");
});
afterEach(() => vi.restoreAllMocks());

function mockRequests(changes: ReadChanges = {}, result = report) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    switch (String(path)) {
      case paths.check: return response(result);
      case paths.file: return response(changes.file || file);
      case paths.translation: return response(changes.record || [record]);
      case paths.bank: return response(changes.bank || bank);
      case paths.project: return response(changes.project || project);
      case "/api/sources/501/translation": {
        const body = JSON.parse(options!.body as string);
        return response({ ...record, content: body.content, selected: false, version: record.version + 1 });
      }
      default: throw new Error(`Unexpected request: ${String(path)}`);
    }
  });
}
function mount(withEditor = false, onLocate?: (sourceId: string) => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["translations", source.id, "301"], [record]);
  const initial = { projectId: "101", projectSetId: "102", fileId: "201", fileVersionId: "401", targetId: "301", sources: [separator, source], editable: true, onLocate };
  const subject = (props = initial) => <QueryClientProvider client={client}><NoticeProvider>
    <TextCheckProvider {...props}>
      <TextCheckActions />
      {withEditor
        ? <TranslationInput source={source} targetId="301" record={record} editable canSelect number={2} />
        : <TextCheckInline sourceId={source.id} number={2} />}
    </TextCheckProvider>
  </NoticeProvider></QueryClientProvider>;
  const view = render(subject());
  return { client, rerender: (patch: Partial<typeof initial>) => view.rerender(subject({ ...initial, ...patch })) };
}
async function check() {
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  return (await screen.findAllByRole("button", { name: "采纳第 2 条建议" }))[0];
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

it("checks saved text and adopts the server replacement into the current account's manual draft", async () => {
  const fetch = mockRequests();
  mount(true);
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已处理");
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "抵達東京。", baseVersion: 6 });
  expect(useWorkspace.getState().drafts[draftKey(source.id, "301", record.contributor_id)]).toBeUndefined();
  expect(useWorkspace.getState().selectedSource).toBe(source.id);
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(fetch.mock.calls.map(([path]) => String(path))).toEqual([paths.check, paths.file, paths.translation, paths.bank, paths.project]);
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ file_version_id: "401", target_id: "301" });
  expect(fetch.mock.calls.slice(1).every(([, options]) => options?.method === "GET")).toBe(true);
  expect((screen.getByRole("checkbox", { name: "第 2 条校对完成" }) as HTMLButtonElement).disabled).toBe(true);
  expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("抵達東京。");
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toBeUndefined());
  expect(fetch.mock.calls.filter(([, options]) => options?.method === "PUT").map(([path, options]) => ({ path,
    body: JSON.parse(options!.body as string) }))).toEqual([{ path: "/api/sources/501/translation", body: { target_id: "301", content: "抵達東京。" } }]);
});

it("checks the current account's visible original and translation drafts without saving, then preserves their draft ownership and baseline", async () => {
  const originalKey = sourceDraftKey(source.id, user.id), target = "人工前缀抵達东经。";
  useWorkspace.getState().setDraft(originalKey, { content: "原文草稿の東京", baseVersion: 4 });
  useWorkspace.getState().setDraft(key, { content: target, baseVersion: 3 });
  const result = { ...report,
    lines: [{ ...report.lines[0], checked_source: "原文草稿の東京", checked_target: target }],
    findings: [{ ...report.findings[0], replacement: "人工前缀抵達東京。" }],
  };
  const fetch = mockRequests({}, result);
  mount();
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已处理");
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({
    file_version_id: "401", target_id: "301",
    drafts: [{ source_id: source.id, source: "原文草稿の東京", target }],
  });
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "人工前缀抵達東京。", baseVersion: 3 });
  expect(useWorkspace.getState().drafts[originalKey]).toEqual({ content: "原文草稿の東京", baseVersion: 4 });
  expect(fetch.mock.calls.filter(([, options]) => options?.method !== "GET")).toHaveLength(1);
});

it("sends only this page's current account and target drafts, including explicit clearing", async () => {
  useWorkspace.getState().setDraft(key, { content: "", baseVersion: 6 });
  useWorkspace.getState().setDraft(sourceDraftKey(source.id, user.id), { content: "", baseVersion: 4 });
  useWorkspace.getState().setDraft(draftKey("neighbor", "301", user.id), { content: "其他页", baseVersion: 1 });
  useWorkspace.getState().setDraft(draftKey(source.id, "other-target", user.id), { content: "其他语言", baseVersion: 1 });
  useWorkspace.getState().setDraft(draftKey(source.id, "301", "other-user"), { content: "其他账号", baseVersion: 1 });
  const fetch = mockRequests({}, { ...report, lines: [], findings: [], skipped: { missing: 0, blank: 1, stale: 0 } });
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await screen.findByText("检查 0 条 · 暂无可检查译文");
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({
    file_version_id: "401", target_id: "301", drafts: [{ source_id: source.id, source: "", target: "" }],
  });
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts[key].content).toBe("");
});

it("excludes separator, ignored and archived drafts from the eligible current page check", async () => {
  const ignored = { ...source, id: "502", requirement: "ignored" as const }, archived = { ...source, id: "503", archived: true };
  for (const row of [separator, ignored, archived]) {
    useWorkspace.getState().setDraft(sourceDraftKey(row.id, user.id), { content: "非翻译原文草稿", baseVersion: 4 });
    useWorkspace.getState().setDraft(draftKey(row.id, "301", user.id), { content: "非翻译译文草稿", baseVersion: 6 });
  }
  useWorkspace.getState().setDraft(key, { content: "抵達东经。", baseVersion: 6 });
  const fetch = mockRequests({}, { ...report, lines: [{ ...report.lines[0], checked_target: "抵達东经。" }] }), view = mount();
  view.rerender({ sources: [separator, ignored, archived, source] });
  await check();
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string).drafts).toEqual([{ source_id: source.id, target: "抵達东经。" }]);
  expect(useWorkspace.getState().drafts[sourceDraftKey(ignored.id, user.id)].content).toBe("非翻译原文草稿");
  expect(fetch).toHaveBeenCalledOnce();
});

it("reads a draft created at the click boundary even before React rerenders the button", async () => {
  const fetch = mockRequests({}, { ...report, lines: [{ ...report.lines[0], checked_target: "刚输入的东经" }] });
  mount();
  const button = screen.getByRole("button", { name: "文本检查" });
  act(() => {
    useWorkspace.getState().setDraft(key, { content: "刚输入的东经", baseVersion: 6 });
    fireEvent.click(button);
  });
  await screen.findByRole("button", { name: "采纳第 2 条建议" });
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string).drafts).toEqual([{ source_id: source.id, target: "刚输入的东经" }]);
});

it("reports an unavailable text check without blaming storage or prefill and keeps both drafts for a retry", async () => {
  const originalKey = sourceDraftKey(source.id, user.id), original = { content: "原文草稿", baseVersion: 4 }, target = { content: "未保存译文", baseVersion: 6 };
  useWorkspace.getState().setDraft(originalKey, original);
  useWorkspace.getState().setDraft(key, target);
  const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('{"error":{"code":"model_unavailable"}}', { status: 503 }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  expect(await screen.findByText("文本检查未完成，你的草稿仍保留，请重试。")).toBeTruthy();
  expect(screen.queryByText("服务暂不可用。请检查存储或预填服务配置，稍后重试。")).toBeNull();
  expect(useWorkspace.getState().drafts[originalKey]).toEqual(original);
  expect(useWorkspace.getState().drafts[key]).toEqual(target);
  expect((screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement).disabled).toBe(false);
  expect(fetch).toHaveBeenCalledOnce();
});

it.each(["content", "baseVersion"] as const)("marks a checked draft stale if its %s changes before the response", async changed => {
  const pending = deferred<Response>(), original = { content: "人工抵達东经。", baseVersion: 6 };
  useWorkspace.getState().setDraft(key, original);
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => pending.promise);
  mount();fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  act(() => useWorkspace.getState().setDraft(key, changed === "content" ? { ...original, content: "继续人工修改" } : { ...original, baseVersion: 7 }));
  await act(async () => pending.resolve(response({ ...report, lines: [{ ...report.lines[0], checked_target: original.content }] })));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(useWorkspace.getState().drafts[key]).toEqual(changed === "content" ? { ...original, content: "继续人工修改" } : { ...original, baseVersion: 7 });
  expect(fetch).toHaveBeenCalledOnce();
});

it("does not replace its captured draft after the user edits it during adoption reads", async () => {
  const pending = deferred<Response>(), target = "人工抵達东经。";
  useWorkspace.getState().setDraft(key, { content: target, baseVersion: 6 });
  const fetch = mockRequests({}, { ...report, lines: [{ ...report.lines[0], checked_target: target }] }), original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.translation ? pending.promise : original(path, options));
  mount();fireEvent.click(await check());
  await waitFor(() => expect(fetch.mock.calls.map(([path]) => String(path))).toContain(paths.translation));
  act(() => useWorkspace.getState().setDraft(key, { content: "采用时继续写的正文", baseVersion: 6 }));
  await act(async () => pending.resolve(response([record])));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(useWorkspace.getState().drafts[key].content).toBe("采用时继续写的正文");
});

it("can adopt into a first unsaved translation when its saved baseline is empty", async () => {
  useWorkspace.getState().setDraft(key, { content: "抵達东经。", baseVersion: 0 });
  const result = { ...report, lines: [{ ...report.lines[0], translation_id: "0", translation_version: 0,
    translation_source_text_version: 0, target: "", checked_target: "抵達东经。" }] };
  const fetch = mockRequests({ record: [] }, result), { client } = mount();
  act(() => client.setQueryData(["translations", source.id, "301"], []));
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已处理");
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "抵達東京。", baseVersion: 0 });
  expect(fetch.mock.calls.filter(([, options]) => options?.method !== "GET")).toHaveLength(1);
});

it("can check and adopt its own translation draft over an unchanged stale saved translation", async () => {
  const staleRecord = { ...record, source_text_version: 2 }, target = "抵達东经。人工草稿";
  useWorkspace.getState().setDraft(key, { content: target, baseVersion: 6 });
  const result = { ...report, lines: [{ ...report.lines[0], translation_source_text_version: 2, checked_target: target }],
    findings: [{ ...report.findings[0], replacement: "抵達東京。人工草稿" }] };
  const fetch = mockRequests({ record: [staleRecord] }, result), { client } = mount();
  act(() => client.setQueryData(["translations", source.id, "301"], [staleRecord]));
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已处理");
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "抵達東京。人工草稿", baseVersion: 6 });
  expect(fetch.mock.calls.filter(([, options]) => options?.method !== "GET")).toHaveLength(1);
});

it("requests active location on either the pending summary or successful adoption", async () => {
  const locate = vi.fn();mockRequests();mount(false, locate);
  const suggestion = await check();
  fireEvent.click(screen.getByRole("button", { name: "定位首处建议" }));
  expect(locate).toHaveBeenCalledWith(source.id);
  fireEvent.click(suggestion);
  await screen.findByText("检查 1 条 · 建议已处理");
  expect(locate).toHaveBeenCalledTimes(2);
});

it.each([
  ["current original version", { file: { ...file, file: { ...file.file, active_version_id: "402" } } }],
  ["source text", { file: { ...file, sources: [separator, { ...source, content: "変更済み", text_version: 4 }] } }],
  ["source requirement", { file: { ...file, sources: [separator, { ...source, requirement: "ignored" }] } }],
  ["translation identity", { record: [{ ...record, id: "602" }] }],
  ["translation version", { record: [{ ...record, version: 7 }] }],
  ["translation text", { record: [{ ...record, content: "另一份正文。" }] }],
  ["translation source version", { record: [{ ...record, source_text_version: 2 }] }],
  ["glossary version", { bank: { ...bank, version: 9 } }],
  ["write permission", { project: { ...project, permissions: ["file.read"] } }],
  ["current team", { project: { ...project, project: { ...project.project, team_id: "902" } } }],
  ["current target", { project: { ...project, targets: [] } }],
] as const)("does not adopt after a fresh read changes the %s", async (_reason, changes) => {
  const fetch = mockRequests(changes as ReadChanges);
  mount();
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  expect(fetch.mock.calls.every(([, options]) => options?.method !== "PUT" && options?.method !== "PATCH")).toBe(true);
});

it.each([key, sourceDraftKey(source.id, user.id)])("keeps an existing local draft (%s) and disables adoption", async draft => {
  const fetch = mockRequests();
  mount();
  await check();
  act(() => useWorkspace.getState().setDraft(draft, { content: "人工尚未保存的內容", baseVersion: 6 }));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(useWorkspace.getState().drafts[draft].content).toBe("人工尚未保存的內容");
  expect(fetch).toHaveBeenCalledOnce();
});

it("does not replace text typed while fresh reads are pending", async () => {
  const pending = deferred<Response>();
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.translation ? pending.promise : original(path, options));
  mount();
  fireEvent.click(await check());
  await waitFor(() => expect(fetch.mock.calls.map(([path]) => String(path))).toContain(paths.translation));
  act(() => useWorkspace.getState().setDraft(key, { content: "等待期間正在輸入", baseVersion: 6 }));
  await act(async () => pending.resolve(response([record])));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "等待期間正在輸入", baseVersion: 6 });
});

it("rejects a newer visible source even when the pending HTTP snapshot still matches", async () => {
  const pending = deferred<Response>();
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.file ? pending.promise : original(path, options));
  const view = mount();
  fireEvent.click(await check());
  await waitFor(() => expect(fetch.mock.calls.map(([path]) => String(path))).toContain(paths.file));
  view.rerender({ sources: [separator, { ...source, content: "新しい原文", text_version: 4 }] });
  await act(async () => pending.resolve(response(file)));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
});

it("marks suggestions stale when a shared translation cache changes", async () => {
  const fetch = mockRequests();
  const { client } = mount();
  await check();
  act(() => client.setQueryData(["translations", source.id, "301"], [{ ...record, version: 7 }]));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(fetch).toHaveBeenCalledOnce();
});

it("preserves a newer row cache while an older fresh-read response is delayed", async () => {
  const pending = deferred<Response>();
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.file ? pending.promise : original(path, options));
  const { client } = mount();
  fireEvent.click(await check());
  await waitFor(() => expect(fetch.mock.calls.map(([path]) => String(path))).toContain(paths.file));
  const newer = { ...record, content: "稍後保存的新譯文", version: 7 };
  act(() => client.setQueryData(["translations", source.id, "301"], [newer]));
  await act(async () => pending.resolve(response(file)));
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(client.getQueryData(["translations", source.id, "301"])).toEqual([newer]);
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
});

it("keeps repeated-text suggestions manual and never computes a replacement in the browser", async () => {
  const fetch = mockRequests({}, { ...report, findings: [{ ...report.findings[0], kind: "typo", replacement: "" }] });
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  const suggestion = await screen.findByRole("button", { name: "采纳第 2 条建议" }) as HTMLButtonElement;
  expect(suggestion.disabled).toBe(true);
  expect(document.getElementById(suggestion.getAttribute("aria-describedby")!)?.textContent).toBe("这段文字重复出现，请手动修改。");
  fireEvent.click(suggestion);
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
});

it("lets the user cancel a pending check and ignores a late response before retrying", async () => {
  const pending = deferred<Response>();
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementationOnce(() => pending.promise);
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  fireEvent.click(await screen.findByRole("button", { name: "取消文本检查" }));
  expect(fetch.mock.calls[0][1]!.signal!.aborted).toBe(true);
  await act(async () => pending.resolve(response(report)));
  expect(screen.queryByRole("button", { name: "定位首处建议" })).toBeNull();
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(screen.queryByText(/^检查 \d+ 条/)).toBeNull();
  fetch.mockImplementation(original);
  await check();
});

it.each(["page", "account", "team", "target", "version"])("aborts a pending check when the %s changes and does not display its response", async kind => {
  const pending = deferred<Response>();
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(() => pending.promise);
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  if (kind === "page") view.rerender({ fileId: "202" });
  if (kind === "target") view.rerender({ targetId: "302" });
  if (kind === "version") view.rerender({ fileVersionId: "402" });
  if (kind === "account") act(() => useWorkspace.getState().setUser({ ...user, id: "803" }));
  if (kind === "team") act(() => useWorkspace.getState().setActiveTeam("902"));
  expect(fetch.mock.calls[0][1]!.signal!.aborted).toBe(true);
  await act(async () => pending.resolve(response(report)));
  expect(screen.queryByRole("button", { name: "定位首处建议" })).toBeNull();
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(screen.queryByText(/^检查 \d+ 条/)).toBeNull();
  expect(useWorkspace.getState().drafts).toEqual({});
});

it("does not publish an old adoption read into a new account's cache", async () => {
  const pending = deferred<Response>();
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.translation ? pending.promise : original(path, options));
  const { client } = mount();
  fireEvent.click(await check());
  await waitFor(() => expect(fetch.mock.calls.map(([path]) => String(path))).toContain(paths.translation));
  act(() => useWorkspace.getState().setUser({ ...user, id: "803" }));
  client.removeQueries();
  await act(async () => pending.resolve(response([record])));
  expect(client.getQueryData(["file", "201"])).toBeUndefined();
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(screen.queryByRole("button", { name: "定位首处建议" })).toBeNull();
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(screen.queryByText(/^检查 \d+ 条/)).toBeNull();
});

it("keeps the suggestion unapplied after a permission error and allows a fresh retry", async () => {
  const fetch = mockRequests();
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((path, options) => String(path) === paths.project
    ? Promise.resolve(new Response('{"error":{"code":"forbidden"}}', { status: 403 })) : original(path, options));
  mount();
  fireEvent.click(await check());
  expect(await screen.findByText("当前账号没有这项操作的权限。")).toBeTruthy();
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
  fetch.mockImplementation(original);
  fireEvent.click(screen.getByRole("button", { name: "采纳第 2 条建议" }));
  await screen.findByText("检查 1 条 · 建议已处理");
});

it("does not offer another adoption for the same line once its first suggestion becomes a draft", async () => {
  const result = { ...report, findings: [...report.findings, { ...report.findings[0], kind: "typo" as const, reason: "另一項建議" }] };
  mockRequests({}, result);
  mount();
  fireEvent.click(await check());
  await screen.findByText("检查 1 条 · 建议已过期");
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(useWorkspace.getState().drafts[key].content).toBe(report.findings[0].replacement);
});

it("keeps filtered diagnostics out of the user interface without rendering an empty range note", async () => {
  mockRequests({}, { ...report, filtered: 1 });
  mount();
  await check();
  expect(screen.queryByText(/未通过验证/)).toBeNull();
  expect(screen.queryByText(/未检查|未涵盖全部术语/)).toBeNull();
});

it("disables check on historical or read-only content and reports empty results without draft writes", async () => {
  const fetch = mockRequests({}, { ...report, findings: [], skipped: { missing: 2, blank: 1, stale: 1 }, filtered: 2, glossary_truncated: true });
  const view = mount();
  view.rerender({ editable: false });
  const button = screen.getByRole("button", { name: "文本检查" }) as HTMLButtonElement;
  expect(button.disabled).toBe(true);
  fireEvent.click(button);
  expect(fetch).not.toHaveBeenCalled();
  view.rerender({ editable: true });
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  expect(await screen.findByText("检查 1 条 · 未发现术语或错字问题")).toBeTruthy();
  expect(screen.getByText("4 条空白或待核对译文未检查 · 本次未涵盖全部术语")).toBeTruthy();
  expect(screen.queryByText(/未通过验证/)).toBeNull();
  expect(useWorkspace.getState().drafts).toEqual({});
});

function HighlightProbe({ content }: { content: string }) {
  const draft = useWorkspace(state => state.drafts[draftKey(source.id, "301", state.user?.id || "")]);
  const ranges = useTextCheckHighlights(source.id, draft?.content ?? content);
  return <output aria-label="高亮范围">{JSON.stringify(ranges)}</output>;
}
function mountInline(onLocate = vi.fn()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(["translations", source.id, "301"], [record]);
  const props = { projectId: "101", projectSetId: "102", fileId: "201", fileVersionId: "401", targetId: "301", sources: [separator, source], editable: true, onLocate };
  const content = (stage = "translation", highlightContent = record.content) => <QueryClientProvider client={client}><NoticeProvider>
    <TextCheckProvider {...props}>
      <div data-testid="check-actions"><TextCheckActions><button type="button">自动翻译</button></TextCheckActions></div>
      <div aria-label={stage}><TextCheckInline sourceId={source.id} number={2} /></div>
      <HighlightProbe content={highlightContent} />
    </TextCheckProvider>
  </NoticeProvider></QueryClientProvider>;
  const view = render(content());
  return { client, onLocate, rerender: (stage: string, highlightContent = record.content) => view.rerender(content(stage, highlightContent)) };
}
async function checkInline() {
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  return await screen.findByRole("button", { name: "定位首处建议" });
}
const highlights = () => JSON.parse(screen.getByLabelText("高亮范围").textContent!) as { start: number; end: number }[];

it("keeps Agent actions concise and locates the first pending inline suggestion without copying its full finding", async () => {
  const fetch = mockRequests(), view = mountInline();
  const pending = await checkInline();
  expect(pending.textContent).toBe("1 处待确认");
  const actions = screen.getByTestId("check-actions");
  expect(within(actions).getByRole("button", { name: "自动翻译" })).toBeTruthy();
  expect(within(actions).queryByText(report.findings[0].before)).toBeNull();
  expect(within(actions).queryByText(report.findings[0].reason)).toBeNull();
  expect(screen.queryByRole("region", { name: "文本检查建议" })).toBeNull();
  expect(document.querySelector(".text-check-inline-change del")?.textContent).toBe("东经");
  expect(document.querySelector(".text-check-inline-change ins")?.textContent).toBe("東京");
  expect(document.querySelector(".text-check-inline-suggestion")?.getAttribute("title")).toBe(report.findings[0].reason);
  expect(highlights()).toEqual([{ start: 2, end: 4 }]);
  fireEvent.click(pending);
  expect(view.onLocate).toHaveBeenCalledWith(source.id);
  expect(fetch).toHaveBeenCalledOnce();
});

it("explains checking visible drafts before automatic translation without submitting or saving on focus", () => {
  const fetch = mockRequests();
  useWorkspace.getState().setDraft(key, { content: "仍在编辑的译文", baseVersion: record.version });
  mountInline();
  const actions = screen.getByTestId("check-actions"), buttons = within(actions).getAllByRole("button");
  expect(buttons.map(button => button.textContent)).toEqual(["文本检查", "自动翻译"]);
  fireEvent.focus(buttons[0]);
  const tooltip = screen.getByRole("tooltip");
  expect(tooltip.textContent).toContain("包括你的未保存草稿");
  expect(tooltip.textContent).toContain("采纳只改你的本地草稿，不自动保存或完成校对");
  expect(buttons[0].getAttribute("aria-describedby")).toBe(tooltip.id);
  expect(useWorkspace.getState().drafts[key]).toEqual({ content: "仍在编辑的译文", baseVersion: record.version });
  expect(fetch).not.toHaveBeenCalled();
});

it.each([
  ["检查 1 条 · 未发现术语或错字问题", report.lines],
  ["检查 0 条 · 暂无可检查译文", []],
] as const)("shows an empty inline check as %s while preserving its skipped and truncated range", async (summary, lines) => {
  const fetch = mockRequests({}, { ...report, lines: [...lines], findings: [], skipped: { missing: 2, blank: 1, stale: 1 }, glossary_truncated: true });
  mountInline();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  const actions = screen.getByTestId("check-actions");
  expect(await within(actions).findByText(summary)).toBeTruthy();
  expect(within(actions).getByText("4 条空白或待核对译文未检查 · 本次未涵盖全部术语")).toBeTruthy();
  expect(within(actions).queryByRole("button", { name: "定位首处建议" })).toBeNull();
  expect(within(actions).queryByText("建议已处理")).toBeNull();
  expect(useWorkspace.getState().drafts).toEqual({});
  expect(fetch).toHaveBeenCalledOnce();
});

it("ignores an inline suggestion locally while preserving both checked drafts and making no text write", async () => {
  const originalKey = sourceDraftKey(source.id, user.id), original = { content: "原文草稿", baseVersion: 4 }, target = { content: "抵達东经。人工草稿", baseVersion: 3 };
  useWorkspace.getState().setDraft(originalKey, original);useWorkspace.getState().setDraft(key, target);
  const fetch = mockRequests({}, { ...report, lines: [{ ...report.lines[0], checked_source: original.content, checked_target: target.content }] });
  mountInline();await checkInline();
  fireEvent.click(screen.getByRole("button", { name: "忽略第 2 条建议" }));
  expect(screen.queryByRole("button", { name: "定位首处建议" })).toBeNull();
  expect(within(screen.getByTestId("check-actions")).getByText("检查 1 条 · 建议已处理")).toBeTruthy();
  expect(screen.queryByLabelText("第 2 条修改建议")).toBeNull();
  expect(highlights()).toEqual([]);
  expect(useWorkspace.getState().drafts[originalKey]).toEqual(original);
  expect(useWorkspace.getState().drafts[key]).toEqual(target);
  expect(fetch).toHaveBeenCalledOnce();
});

it("adopts inline through the same fresh permission and baseline reads into a draft without saving", async () => {
  const fetch = mockRequests(), view = mountInline();await checkInline();
  fireEvent.click(screen.getByRole("button", { name: "采纳第 2 条建议" }));
  await waitFor(() => expect(useWorkspace.getState().drafts[key]).toEqual({ content: "抵達東京。", baseVersion: 6 }));
  expect(within(screen.getByTestId("check-actions")).getByText("检查 1 条 · 建议已处理")).toBeTruthy();
  expect(screen.queryByLabelText("第 2 条修改建议")).toBeNull();
  expect(highlights()).toEqual([]);
  expect(view.onLocate).toHaveBeenCalledWith(source.id);
  expect(fetch.mock.calls.map(([path]) => String(path))).toEqual([paths.check, paths.file, paths.translation, paths.bank, paths.project]);
  expect(fetch.mock.calls.slice(1).every(([, options]) => options?.method === "GET")).toBe(true);
});

it("retains inline findings and highlights when switching translation and proofreading, then hides them after draft edits", async () => {
  const fetch = mockRequests(), view = mountInline();await checkInline();
  view.rerender("proofread");
  expect(screen.getByLabelText("proofread").querySelector(".text-check-inline-suggestion")).toBeTruthy();
  expect(screen.getByRole("button", { name: "采纳第 2 条建议" })).toBeTruthy();
  expect(highlights()).toEqual([{ start: 2, end: 4 }]);
  view.rerender("translation");
  expect(screen.getByLabelText("translation").querySelector(".text-check-inline-suggestion")).toBeTruthy();
  act(() => useWorkspace.getState().setDraft(key, { content: "继续输入的东经", baseVersion: 6 }));
  expect(screen.queryByRole("button", { name: "采纳第 2 条建议" })).toBeNull();
  expect(screen.queryByRole("button", { name: "定位首处建议" })).toBeNull();
  const actions = screen.getByTestId("check-actions");
  expect(within(actions).getByText("检查 1 条 · 建议已过期")).toBeTruthy();
  expect(within(actions).queryByText("检查 1 条 · 建议已处理")).toBeNull();
  expect(highlights()).toEqual([]);
  expect(useWorkspace.getState().drafts[key].content).toBe("继续输入的东经");
  expect(fetch).toHaveBeenCalledOnce();
});

it("merges overlapping literal highlights, supports repeated manual matches and excludes ignored suggestions", async () => {
  const target = "ababa aba", findings = [
    { ...report.findings[0], before: "aba", after: "xyz", replacement: "" },
    { ...report.findings[0], before: "bab", after: "zz", replacement: "azza aba" },
  ];
  const fetch = mockRequests({}, { ...report, lines: [{ ...report.lines[0], target }], findings });
  const view = mountInline();
  act(() => view.client.setQueryData(["translations", source.id, "301"], [{ ...record, content: target }]));
  view.rerender("translation", target);await checkInline();
  expect(highlights()).toEqual([{ start: 0, end: 5 }, { start: 6, end: 9 }]);
  const buttons = screen.getAllByRole("button", { name: "采纳第 2 条建议" }) as HTMLButtonElement[];
  expect(buttons[0].disabled).toBe(true);expect(buttons[1].disabled).toBe(false);
  fireEvent.click(screen.getAllByRole("button", { name: "忽略第 2 条建议" })[0]);
  expect(highlights()).toEqual([{ start: 1, end: 4 }]);
  expect(screen.getByRole("button", { name: "定位首处建议" }).textContent).toBe("1 处待确认");
  expect(fetch).toHaveBeenCalledOnce();
});

it("leaves standalone translation editors without a check context free of inline findings and highlights", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  render(<><TextCheckInline sourceId={source.id} number={2} /><HighlightProbe content={record.content} /></>);
  expect(highlights()).toEqual([]);
  expect(screen.queryByLabelText("第 2 条修改建议")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});
