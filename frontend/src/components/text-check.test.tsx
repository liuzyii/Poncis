import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { Page, PageDetail, ProjectDetail, Source, TermBase, TextCheckField, TextCheckReport, Translation } from "../lib/types";
import { TextCheckActions, TextCheckInline, TextCheckProvider, useTextCheckHighlights } from "./text-check";
import { NoticeProvider } from "./ui";

const page: Page = {
  id: "201",
  project_id: "101",
  name: "page.jpg",
  display_name: "page",
  kind: "image",
  order_key: 1,
  asset_id: null,
};
const translation: Translation = {
  id: "601",
  source_id: "501",
  content: "抵達东经。",
  created_by: "802",
  creator_name: "校對者",
  created_at: null,
};
const source: Source = {
  id: "501",
  page_id: "201",
  order: 2,
  raw: "東京へ行こう",
  x: 0.3,
  y: 0.4,
  position_type: "inside",
  translation,
};
const separator: Source = { ...source, id: "500", order: 1, raw: "", translation: undefined };
const file: PageDetail = { page, sources: [separator, source] };
const bank: TermBase = {
  id: "701",
  project_set_id: "102",
  source_language: "ja",
  target_language: "zh-TW",
  version: 8,
};
const project: ProjectDetail = {
  project: {
    id: "101",
    team_id: "901",
    project_set_id: "102",
    name: "第一話",
    description: "",
    source_language: "ja",
    status: "active",
    created_at: "",
    version: 1,
  },
  permissions: ["file.read", "translation.edit"],
};
const report: TextCheckReport = {
  page_id: "201",
  term_base_id: "701",
  term_base_version: 8,
  lines: [{ source_id: "501", source: source.raw, field: "translation", record_id: translation.id, target: translation.content }],
  findings: [
    {
      source_id: "501",
      field: "translation",
      kind: "term",
      before: "东经",
      after: "東京",
      reason: "與共享術語一致",
      replacement: "抵達東京。",
    },
  ],
  skipped: { missing: 0, blank: 0, stale: 0 },
  filtered: 0,
  glossary_truncated: false,
};
const key = draftKey("501", "801");
const paths = {
  check: "/api/pages/201/check-text",
  file: "/api/pages/201",
  bank: "/api/project-sets/102/term-base",
  project: "/api/projects/101",
};
const user = {
  id: "801",
  name: "譯者",
  email: "translator@example.invalid",
  admin: false,
  disabled: false,
  is_placeholder: false,
};
const response = (data: unknown) => new Response(JSON.stringify(data));
type ReadChanges = { file?: PageDetail; bank?: TermBase; project?: ProjectDetail };

beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(user);
  useWorkspace.getState().setActiveTeam("901");
});
afterEach(() => vi.restoreAllMocks());

function mockRequests(changes: ReadChanges = {}, result: TextCheckReport = report) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (path) => {
    switch (String(path)) {
      case paths.check: return response(result);
      case paths.file: return response(changes.file || file);
      case paths.bank: return response(changes.bank || bank);
      case paths.project: return response(changes.project || project);
      default: throw new Error(`Unexpected request: ${String(path)}`);
    }
  });
}
function mount(onLocate?: (sourceId: string) => void) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  });
  const initial = {
    projectId: "101",
    projectSetId: "102",
    pageId: "201",
    pageKind: "image" as Page["kind"],
    sources: [separator, source],
    visibleSources: undefined as readonly Source[] | undefined,
    editable: true,
    onLocate,
  };
  const subject = (props = initial) => (
    <QueryClientProvider client={client}>
      <NoticeProvider>
        <TextCheckProvider {...props}>
          <TextCheckActions />
          <TextCheckInline sourceId="501" number={2} field="translation" />
          <TextCheckInline sourceId="501" number={2} field="proof" />
          <HighlightProbe content={translation.content} field="translation" />
          <HighlightProbe content={props.sources.find(value => value.id === source.id)?.proof?.content || ""} field="proof" />
        </TextCheckProvider>
      </NoticeProvider>
    </QueryClientProvider>
  );
  const view = render(subject());
  return {
    client,
    rerender: (patch: Partial<typeof initial>) => view.rerender(subject({ ...initial, ...patch })),
  };
}
function HighlightProbe({ content, field = "translation" }: { content: string; field?: TextCheckField }) {
  const draft = useWorkspace((state) => state.drafts[(field === "proof" ? proofDraftKey : draftKey)("501", state.user?.id || "")]);
  const ranges = useTextCheckHighlights("501", draft?.content ?? content, field);
  return <output aria-label={field === "proof" ? "校对高亮范围" : "高亮范围"}>{JSON.stringify(ranges)}</output>;
}
const highlights = (field: TextCheckField = "translation") => JSON.parse(screen.getByLabelText(field === "proof" ? "校对高亮范围" : "高亮范围").textContent!) as { start: number; end: number }[];
async function check() {
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  return (await screen.findAllByRole("button", { name: /采纳第 2 条.*建议/ }))[0];
}

it("checks the page, shows a finding and adopts it into the current account's draft", async () => {
  const fetch = mockRequests();
  mount();
  const suggestion = await check();
  expect(document.querySelector(".text-check-summary")?.textContent).toBe("1 处待确认");
  fireEvent.click(screen.getByRole("button", { name: "定位建议" }));
  expect(useWorkspace.getState().selectedSource).toBe("501");
  expect(highlights()).toEqual([{ start: 2, end: 4 }]);
  fireEvent.click(suggestion);
  await waitFor(() =>
    expect(useWorkspace.getState().drafts[key]).toEqual({ content: "抵達東京。" }),
  );
  expect(useWorkspace.getState().selectedSource).toBe("501");
  expect(screen.queryByRole("button", { name: /采纳第 2 条.*建议/ })).toBeNull();
  expect(document.querySelector(".text-check-summary")).toBeNull();
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({
    page_id: "201",
  });
  expect(fetch.mock.calls.map(([path]) => String(path))).toEqual([
    paths.check,
    paths.file,
    paths.bank,
    paths.project,
  ]);
});

it("checks and adopts the proof independently, then checks translation after clearing proof", async () => {
  const proof = { ...translation, id: "602" }, withProof = { ...source, proof }, proofKey = proofDraftKey(source.id, user.id);
  const proofFile = { ...file, sources: [withProof] };
  useWorkspace.getState().setDraft(key, { content: "待保存译文抵達东经。" });
  useWorkspace.getState().setDraft(proofKey, { content: "校对抵達东经。" });
  const proofReport: TextCheckReport = {
    ...report,
    lines: [{ ...report.lines[0], field: "proof", record_id: proof.id, target: proof.content, checked_target: "校对抵達东经。" }],
    findings: [{ ...report.findings[0], field: "proof", replacement: "校对抵達東京。" }],
  };
  const fetch = mockRequests({ file: proofFile, project: { ...project, permissions: ["file.read", "translation.select"] } }, proofReport);
  const view = mount();
  view.rerender({ sources: [withProof] });
  const suggestion = await check();
  expect(highlights()).toEqual([]);
  expect(highlights("proof")).toEqual([{ start: 4, end: 6 }]);
  act(() => useWorkspace.getState().setDraft(key, { content: "继续修改译文抵達东经。" }));
  fireEvent.click(suggestion);
  await waitFor(() => expect(useWorkspace.getState().drafts[proofKey]?.content).toBe("校对抵達東京。"));
  expect(useWorkspace.getState().drafts[key]?.content).toBe("继续修改译文抵達东经。");
  expect(document.querySelector(".text-check-summary")).toBeNull();

  act(() => useWorkspace.getState().setDraft(proofKey, { content: "" }));
  const fallback: TextCheckReport = {
    ...report,
    lines: [{ ...report.lines[0], checked_target: "继续修改译文抵達东经。" }],
  };
  fetch.mockImplementation(async path => path === paths.check ? response(fallback) : response(proofFile));
  await check();
  expect(highlights("proof")).toEqual([]);
  expect(highlights()).toEqual([{ start: 8, end: 10 }]);
  expect(JSON.parse(fetch.mock.calls.at(-1)![1]!.body as string).drafts).toEqual([
    { source_id: "501", target: "继续修改译文抵達东经。", proof: "" },
  ]);
});

it.each([1, 0])("shows a clean check of %i lines only in a dismissible notice without leaving a result area", async count => {
  mockRequests({}, {
    ...report,
    lines: count ? report.lines : [],
    findings: [],
    skipped: { missing: 2, blank: 1, stale: 0 },
    glossary_truncated: true,
  });
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  const message = count ? "已检查 1 条，未发现明确问题。" : "暂无可检查正文。";
  const notice = await screen.findByText(message);
  expect(notice.closest(".notice")).toBeTruthy();
  expect(document.querySelector(".text-check-summary")).toBeNull();
  expect(document.querySelector(".text-check-meta")).toBeNull();
  expect(screen.queryByLabelText("第 2 条修改建议")).toBeNull();
  expect(highlights()).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "关闭提示" }));
  expect(screen.queryByText(message)).toBeNull();
  expect(document.querySelector(".text-check")?.textContent).toBe("文本检查");
});

it("does not announce a clean result for a draft changed while checking", async () => {
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  act(() => useWorkspace.getState().setDraft(key, { content: "检查期间继续修改的译文" }));
  await act(async () => finish(response({ ...report, findings: [] })));
  expect(screen.getByText("内容已变化，请重新检查。").closest(".notice")).toBeTruthy();
  expect(screen.queryByText("已检查 1 条，未发现明确问题。")).toBeNull();
  expect(document.querySelector(".text-check-summary")).toBeNull();
  expect(useWorkspace.getState().drafts[key]?.content).toBe("检查期间继续修改的译文");
});

it("checks visible original and translation drafts without saving them", async () => {
  const originalKey = sourceDraftKey("501", user.id);
  useWorkspace.getState().setDraft(originalKey, { content: "原文草稿の東京" });
  useWorkspace.getState().setDraft(key, { content: "人工前缀抵達东经。" });
  const result: TextCheckReport = {
    ...report,
    lines: [
      {
        ...report.lines[0],
        checked_source: "原文草稿の東京",
        checked_target: "人工前缀抵達东经。",
      },
    ],
  };
  const fetch = mockRequests({}, result);
  mount();
  await check();
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({
    page_id: "201",
    drafts: [{ source_id: "501", source: "原文草稿の東京", target: "人工前缀抵達东经。" }],
  });
  expect(useWorkspace.getState().drafts[originalKey].content).toBe("原文草稿の東京");
});

it.each([false, true])("checks an image entry with a blank saved original, using its translation draft when present (%s)", async withDraft => {
  const blank = { ...source, raw: "" }, blankFile = { ...file, sources: [blank] };
  if (withDraft) useWorkspace.getState().setDraft(key, { content: "人工前缀抵達东经。" });
  const checkedTarget = withDraft ? "人工前缀抵達东经。" : translation.content;
  mockRequests({ file: blankFile }, {
    ...report,
    lines: [{ ...report.lines[0], source: "", ...(withDraft ? { checked_target: checkedTarget } : {}) }],
    findings: [{ ...report.findings[0], kind: "typo", replacement: checkedTarget.replace("东经", "東京") }],
  });
  mount().rerender({ sources: [blank] });
  fireEvent.click(await check());
  await waitFor(() => expect(useWorkspace.getState().drafts[key]?.content).toBe(checkedTarget.replace("东经", "東京")));
  expect(blank.raw).toBe("");
});

it("excludes text separators even when an obsolete translation draft remains", async () => {
  useWorkspace.getState().setDraft(draftKey(separator.id, user.id), { content: "过时的分隔行草稿" });
  const fetch = mockRequests();
  mount().rerender({ pageKind: "text" });
  await check();
  expect(JSON.parse(fetch.mock.calls[0][1]!.body as string)).toEqual({ page_id: "201" });
  expect(useWorkspace.getState().drafts[draftKey(separator.id, user.id)]?.content).toBe("过时的分隔行草稿");
});

it("marks a suggestion stale when the visible original changes before adoption", async () => {
  const fetch = mockRequests();
  const view = mount();
  await check();
  expect(fetch).toHaveBeenCalledOnce();
  view.rerender({ sources: [separator, { ...source, raw: "変更済み" }] });
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: /采纳第 2 条.*建议/ })).toBeNull(),
  );
  expect(document.querySelector(".text-check-summary")).toBeNull();
  expect(useWorkspace.getState().drafts[key]).toBeUndefined();
});

it("aborts a pending check when the target changes and ignores its result", async () => {
  let finish!: (value: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise((resolve) => { finish = resolve; }),
  );
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  view.rerender({ pageId: "202" });
  expect(fetch.mock.calls[0][1]!.signal!.aborted).toBe(true);
  await act(async () => finish(response({ ...report, findings: [] })));
  expect(document.querySelector(".text-check-result")).toBeNull();
  expect(screen.queryByText("已检查 1 条，未发现明确问题。")).toBeNull();
});

it("aborts a pending check when the login identity changes and ignores its result", async () => {
  let finish!: (value: Response) => void;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise((resolve) => { finish = resolve; }),
  );
  mount();
  fireEvent.click(screen.getByRole("button", { name: "文本检查" }));
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  act(() => useWorkspace.setState(state => ({ identityVersion: state.identityVersion + 1 })));
  expect(fetch.mock.calls[0][1]!.signal!.aborted).toBe(true);
  await act(async () => finish(response({ ...report, findings: [] })));
  expect(document.querySelector(".text-check-result")).toBeNull();
  expect(screen.queryByText("已检查 1 条，未发现明确问题。")).toBeNull();
});

it("renders no findings or highlights without a provider", () => {
  render(<><TextCheckInline sourceId="501" number={1} field="translation" /><HighlightProbe content="抵達东经。" /></>);
  expect(highlights()).toEqual([]);
  expect(screen.queryByLabelText("第 1 条修改建议")).toBeNull();
});

it("keeps both fields' multiple findings independent and composes consecutive adoptions", async () => {
 const text="东经的天气睛朗。", translated={...translation,content:text}, proof={...translated,id:"602"};
 const both={...source,translation:translated,proof}, bothFile={...file,sources:[both]};
 const result:TextCheckReport={...report,
  lines:(["translation","proof"] as const).map(field=>({...report.lines[0],field,record_id:field==="proof"?proof.id:translated.id,target:text})),
  findings:(["translation","proof"] as const).flatMap(field=>[
   {...report.findings[0],field,replacement:"東京的天气睛朗。"},
   {...report.findings[0],field,kind:"typo" as const,before:"睛朗",after:"晴朗",replacement:"东经的天气晴朗。"},
  ]),
 };
 mockRequests({file:bothFile,project:{...project,permissions:["file.read","translation.edit","translation.select"]}},result);
 const view=mount();view.rerender({sources:[both]});await check();
 expect(within(screen.getByRole("group",{name:"第 2 条译文修改建议"})).getAllByRole("button")).toHaveLength(4);
 expect(within(screen.getByRole("group",{name:"第 2 条校对修改建议"})).getAllByRole("button")).toHaveLength(4);
 fireEvent.click(screen.getByRole("button",{name:"采纳第 2 条译文建议 2"}));
 await waitFor(()=>expect(useWorkspace.getState().drafts[key]?.content).toBe("东经的天气晴朗。"));
 expect(screen.getByRole("button",{name:"采纳第 2 条译文建议 1"})).toBeTruthy();
 fireEvent.click(screen.getByRole("button",{name:"采纳第 2 条译文建议 1"}));
 await waitFor(()=>expect(useWorkspace.getState().drafts[key]?.content).toBe("東京的天气晴朗。"));
 const proofKey=proofDraftKey(source.id,user.id);
 expect(useWorkspace.getState().drafts[proofKey]).toBeUndefined();
 fireEvent.click(screen.getByRole("button",{name:"采纳第 2 条校对建议 3"}));
 await waitFor(()=>expect(useWorkspace.getState().drafts[proofKey]?.content).toBe("東京的天气睛朗。"));
 fireEvent.click(screen.getByRole("button",{name:"采纳第 2 条校对建议 4"}));
 await waitFor(()=>expect(useWorkspace.getState().drafts[proofKey]?.content).toBe("東京的天气晴朗。"));
 expect(useWorkspace.getState().drafts[key]?.content).toBe("東京的天气晴朗。");
 expect(document.querySelector(".text-check-summary")).toBeNull();
});

it("keeps proof suggestions when the translation is edited manually", async () => {
 const proof={...translation,id:"602"}, both={...source,proof};
 const result:TextCheckReport={...report,
  lines:[report.lines[0],{...report.lines[0],field:"proof",record_id:proof.id}],
  findings:[report.findings[0],{...report.findings[0],field:"proof"}],
 };
 mockRequests({file:{...file,sources:[both]}},result);
 const view=mount();view.rerender({sources:[both]});await check();
 act(()=>useWorkspace.getState().setDraft(key,{content:"手工修改译文"}));
 expect(screen.queryByRole("group",{name:"第 2 条译文修改建议"})).toBeNull();
 expect(screen.getByRole("group",{name:"第 2 条校对修改建议"})).toBeTruthy();
});
