import { QueryClient, QueryClientProvider, useMutation } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import {
  TranslationCard,
  TermHighlightedText,
} from "../components/translation-editor";
import {
  capturePageSave,
  savePageSnapshot,
  type PageSaveSnapshot,
} from "../lib/page-drafts";
import { ErrorNotice } from "./ui";
import {
  draftKey,
  proofDraftKey,
  sourceDraftKey,
  useWorkspace,
  type PageDraftScope,
} from "../lib/store";
import { maxContentCharacters } from "../lib/text";
import type { Page, PageDetail, Proof, Source, Translation } from "../lib/types";

const user = {
  id: "member",
  name: "成员",
  email: "member@example.test",
  admin: false,
  disabled: false,
  is_placeholder: false,
};
const page: Page = {
  id: "page",
  project_id: "project",
  name: "page.jpg",
  display_name: "page",
  kind: "image",
  order_key: 1,
  asset_id: "asset",
};
const translation: Translation = {
  id: "translation",
  source_id: "source",
  content: "旧译文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const proof: Proof = {
  id: "proof",
  source_id: "source",
  content: "已校对正文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const source: Source = {
  id: "source",
  page_id: "page",
  order: 1,
  raw: "原文",
  x: 0.2,
  y: 0.3,
  position_type: "inside",
  translation,
  proof,
};
const scope: PageDraftScope = {
  userId: "member",
  teamId: "team",
  projectId: "project",
  pageId: "page",
  sourceIds: ["source"],
};
const translationKey = draftKey("source", "member");
const proofKey = proofDraftKey("source", "member");
const originalKey = sourceDraftKey("source", "member");

function receipt({
  translationRecord = translation,
  proofRecord = proof,
  sourceValue = source,
  translations = [translationRecord],
  proofs = [proofRecord],
  pageId = "page",
  sourceIds = {},
}: {
  translationRecord?: Translation;
  proofRecord?: Proof;
  sourceValue?: Source;
  translations?: Translation[];
  proofs?: Proof[];
  pageId?: string;
  sourceIds?: Record<string, string>;
} = {}) {
  return new Response(
    JSON.stringify({
      pages: [
        {
          page_id: pageId,
          sources: [
            {
              ...sourceValue,
              translation: translationRecord,
              proof: proofRecord,
            },
          ],
          translations,
          proofs,
          source_ids: sourceIds,
        },
      ],
    }),
  );
}

function mount({
  permissions = ["source.edit", "translation.edit", "translation.select"],
  sourceValue = source,
  sourceLanguage = "ja",
  targetLanguage = "zh-TW",
  editable = true,
  persisted = true,
  onDiscard = vi.fn(),
  matchedTerms = [],
  pageScope = scope,
}: {
  permissions?: string[];
  sourceValue?: Source;
  sourceLanguage?: string;
  targetLanguage?: string;
  editable?: boolean;
  persisted?: boolean;
  onDiscard?: () => void | Promise<void>;
  matchedTerms?: readonly { source: string; target: string }[];
  pageScope?: PageDraftScope;
} = {}) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });
  client.setQueryData<PageDetail>(["page", "page"], {
    page,
    sources: [sourceValue],
  });
  function PageHarness({ value, nextPermissions }: {
    value: Source; nextPermissions: string[];
  }) {
    const save = useMutation({
      mutationKey: ["save-page"],
      mutationFn: (snapshot: PageSaveSnapshot) => savePageSnapshot(client, snapshot),
    });
    return <>
      <TranslationCard
        source={value}
        number={1}
        editable={editable}
        permissions={nextPermissions}
        fileKind="image"
        scope={pageScope}
        onSavePage={() => { if (!save.isPending) save.mutate(capturePageSave(pageScope)); }}
        pageSaving={save.isPending}
        persisted={persisted}
        onDiscard={onDiscard}
        sourceLanguage={sourceLanguage}
        targetLanguage={targetLanguage}
        matchedTerms={matchedTerms}
      />
      <ErrorNotice error={save.error}/>
    </>;
  }
  const content = (
    value: Source,
    nextPermissions: string[],
  ) => (
    <QueryClientProvider client={client}>
      <PageHarness value={value} nextPermissions={nextPermissions}/>
    </QueryClientProvider>
  );
  const view = render(content(sourceValue, permissions));
  return {
    ...view,
    client,
    onDiscard,
  };
}

function saveFromInput(field = "译文") {
  fireEvent.keyDown(screen.getByRole("textbox", { name: `${field} · 第 1 条` }), {
    key: "Enter", ctrlKey: true,
  });
}

beforeEach(() => {
  vi.restoreAllMocks();
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user,
    activeTeamId: "team",
    draftHydrationReady: true,
  });
  useWorkspace.getState().setActiveTeam("team");
  useWorkspace.getState().registerPage(scope);
});

it("saves 1,000 mixed Unicode characters with the original whitespace intact", async () => {
  const content = ` \n中${"𠮷".repeat(maxContentCharacters - 5)}\n `;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      expect(body.pages[0].entries[0].translation).toEqual({ content });
      return receipt({
        translationRecord: { ...translation, content },
        translations: [{ ...translation, content }],
      });
    });
  mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(input.maxLength).toBe(-1);
  fireEvent.change(input, { target: { value: content } });
  expect(input.value).toBe(content);
  expect(screen.queryByRole("alert")).toBeNull();
  saveFromInput();
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("keeps an oversized translation draft and prevents a page request through the shortcut", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const content = "𠮷".repeat(maxContentCharacters + 1);
  mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: content } });
  expect(screen.getByRole("alert").textContent).toContain(
    "译文最多允许 1,000 个字符，当前有 1,001 个",
  );
  expect(input.getAttribute("aria-invalid")).toBe("true");
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  fireEvent.keyDown(input, { key: "Enter", metaKey: true });
  expect(fetch).not.toHaveBeenCalled();
  expect(useWorkspace.getState().drafts[translationKey].content).toBe(content);
});

it("edits a translation without creating or saving a proof draft", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      expect(body.pages[0].entries).toEqual([
        {
          source_id: "source",
          translation: { content: "新译文" },
        },
      ]);
      expect(body.request_key).toBeUndefined();
      return receipt({
        translationRecord: { ...translation, content: "新译文" },
        translations: [{ ...translation, content: "新译文" }],
      });
    });
  const view = mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "新译文" } });
  expect(useWorkspace.getState().drafts[translationKey]).toMatchObject({
    content: "新译文",
  });
  expect(useWorkspace.getState().drafts[proofKey]).toBeUndefined();
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
  expect(screen.getByText("待保存")).toBeTruthy();
  saveFromInput();
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
  const detail = view.client.getQueryData<PageDetail>(["page", "page"]);
  expect(detail?.sources[0].translation?.content).toBe("新译文");
  expect(detail?.sources[0].proof?.content).toBe("已校对正文");
});

it("uses the page shortcut from a clean entry to save another entry's draft", async () => {
  const other = { ...source, id: "other", order: 2, translation: undefined, proof: null };
  const otherTranslation = { ...translation, id: "other-translation", source_id: "other", content: "另一条译文" };
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    expect(path).toBe("/api/projects/project/edits");
    expect(JSON.parse(options!.body as string).pages[0].entries).toEqual([
      { source_id: "other", translation: { content: "另一条译文" } },
    ]);
    return new Response(JSON.stringify({ pages: [{
      page_id: "page", sources: [source, { ...other, translation: otherTranslation }],
      translations: [otherTranslation], proofs: [], source_ids: {},
    }] }));
  });
  const view = mount({ pageScope: { ...scope, sourceIds: ["source", "other"] } });
  act(() => {
    view.client.setQueryData<PageDetail>(["page", "page"], { page, sources: [source, other] });
    useWorkspace.getState().setDraft(draftKey("other", "member"), { content: "另一条译文" });
  });
  expect(screen.queryByText("待保存")).toBeNull();
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.getByRole("textbox", { name: "译文 · 第 1 条" }).getAttribute("title")).toContain("保存本页");
  saveFromInput();
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("writes only the proof draft while proofreading", () => {
  mount({ permissions: ["translation.select"] });
  const reference = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(reference.value).toBe(translation.content);
  expect(reference.lang).toBe("zh-TW");
  expect(reference.disabled).toBe(true);
  const input = screen.getByRole("textbox", {
    name: "校对正文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(input.disabled).toBe(false);
  fireEvent.change(input, { target: { value: "新校对正文" } });
  expect(useWorkspace.getState().drafts[proofKey]).toMatchObject({
    content: "新校对正文",
  });
  expect(useWorkspace.getState().drafts[translationKey]).toBeUndefined();
  expect(useWorkspace.getState().drafts[originalKey]).toBeUndefined();
  expect(screen.getByText("待保存")).toBeTruthy();
});

it("saves translation and proof together and merges both receipts", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      expect(body.pages[0].entries).toEqual([
        {
          source_id: "source",
          translation: { content: "合并译文" },
          proof: { content: "合并校对" },
        },
      ]);
      return receipt({
        translationRecord: { ...translation, content: "合并译文" },
        proofRecord: { ...proof, content: "合并校对" },
        translations: [{ ...translation, content: "合并译文" }],
        proofs: [{ ...proof, content: "合并校对" }],
      });
    });
  const view = mount();
  act(() => {
    const state = useWorkspace.getState();
    state.setDraft(translationKey, { content: "合并译文" });
    state.setDraft(proofKey, { content: "合并校对" });
  });
  saveFromInput();
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
  const detail = view.client.getQueryData<PageDetail>(["page", "page"]);
  expect(detail?.sources[0].translation?.content).toBe("合并译文");
  expect(detail?.sources[0].proof?.content).toBe("合并校对");
});

it("prevents duplicate shortcuts and entry reverts while the page save is pending", async () => {
  let finish!: (value: Response) => void;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(
      () => new Promise<Response>((resolve) => { finish = resolve; }),
    );
  mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "请求中的译文" } });
  saveFromInput();
  await waitFor(() => expect(finish).toBeDefined());
  const undo = screen.getByRole("button", {
    name: "撤销第 1 条草稿",
  }) as HTMLButtonElement;
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(undo.disabled).toBe(true);
  expect(input.disabled).toBe(false);
  fireEvent.click(undo);
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  await act(async () => {});
  expect(fetch).toHaveBeenCalledOnce();
  expect(useWorkspace.getState().drafts[translationKey]?.content).toBe(
    "请求中的译文",
  );
  await act(async () =>
    finish(
      receipt({
        translationRecord: { ...translation, content: "请求中的译文" },
        translations: [{ ...translation, content: "请求中的译文" }],
      }),
    ),
  );
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("retains clearing a first translation while its creation is pending", async () => {
  const writes: unknown[] = [];
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(
    async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      writes.push(body);
      if (writes.length === 1)
        return new Promise<Response>((resolve) => { finish = resolve; });
      return receipt({
        translationRecord: { ...translation, content: "" },
        translations: [{ ...translation, content: "" }],
        sourceValue: { ...source, translation: undefined, proof: null },
      });
    },
  );
  mount({
    sourceValue: { ...source, translation: undefined, proof: null },
  });
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(input.value).toBe("");
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  fireEvent.change(input, { target: { value: "首次译文" } });
  saveFromInput();
  await waitFor(() => expect(finish).toBeDefined());
  expect((screen.getByRole("button", { name: "撤销第 1 条草稿" }) as HTMLButtonElement).disabled).toBe(true);
  expect(input.disabled).toBe(false);
  fireEvent.change(input, { target: { value: "" } });
  await act(async () =>
    finish(
      receipt({
        translationRecord: { ...translation, content: "首次译文" },
        translations: [{ ...translation, content: "首次译文" }],
      }),
    ),
  );
  await waitFor(() =>
    expect(useWorkspace.getState().drafts[translationKey]).toMatchObject({
      content: "",
    }),
  );
  expect(input.value).toBe("");
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(
    (writes[1] as { pages: { entries: { translation: { content: string } }[] }[] })
      .pages[0].entries[0].translation,
  ).toEqual({ content: "" });
});

it("saves directly over newer server data without a conflict choice", async () => {
  const writes: unknown[] = [];
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      writes.push(body);
      return receipt({
        translationRecord: { ...translation, content: "后保存的正文" },
        translations: [{ ...translation, content: "后保存的正文" }],
      });
    });
  const view = mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "后保存的正文" } });
  act(() =>
    view.client.setQueryData(["page", "page"], {
      page,
      sources: [
        {
          ...source,
          translation: { ...translation, content: "先保存的正文" },
        },
      ],
    } satisfies PageDetail),
  );
  expect(input.value).toBe("后保存的正文");
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  expect(screen.queryByText(/刚刚被修改过/)).toBeNull();
  fireEvent.keyDown(input, { key: "Enter", ctrlKey: true });
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
  expect(writes).toEqual([
    {
      pages: [
        {
          page_id: "page",
          entries: [{ source_id: "source", translation: { content: "后保存的正文" } }],
        },
      ],
    },
  ]);
  expect(
    view.client.getQueryData<PageDetail>(["page", "page"])?.sources[0]
      .translation?.content,
  ).toBe("后保存的正文");
});

it("still clears a clean revert when there is no pending request", () => {
  mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "临时改动" } });
  fireEvent.change(input, { target: { value: translation.content } });
  expect(useWorkspace.getState().drafts[translationKey]).toBeUndefined();
  expect(input.value).toBe(translation.content);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
});

it("keeps translation read-only for a selection-only reviewer while proof stays editable", () => {
  mount({
    permissions: ["translation.select"],
  });
  const translationInput = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(translationInput.disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  const proofInput = screen.getByRole("textbox", {
    name: "校对正文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(proofInput.disabled).toBe(false);
});

it("does not let translation.edit change the proof text", () => {
  mount({ permissions: ["translation.edit"] });
  const proofInput = screen.getByRole("textbox", {
    name: "校对正文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(proofInput.disabled).toBe(true);
});

it("retains both body fields and their drafts while reopening the original editor", () => {
  mount({
    permissions: ["source.edit", "translation.edit", "translation.select"],
  });
  fireEvent.click(
    screen.getByRole("button", { name: "编辑第 1 条原文" }),
  );
  fireEvent.change(
    screen.getByRole("textbox", { name: "原文 · 第 1 条" }),
    { target: { value: "修正した原文草稿" } },
  );
  expect(screen.getByText("待保存")).toBeTruthy();
  fireEvent.change(
    screen.getByRole("textbox", { name: "译文 · 第 1 条" }),
    { target: { value: "未保存的翻译" } },
  );
  fireEvent.click(
    screen.getByRole("button", { name: "编辑第 1 条原文" }),
  );
  expect(
    screen.queryByRole("textbox", { name: "原文 · 第 1 条" }),
  ).toBeNull();
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("未保存的翻译");
  expect(
    (
      screen.getByRole("textbox", {
        name: "校对正文 · 第 1 条",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe(proof.content);
  expect(useWorkspace.getState().drafts[translationKey]).toMatchObject({
    content: "未保存的翻译",
  });
  expect(useWorkspace.getState().drafts[originalKey]).toMatchObject({
    content: "修正した原文草稿",
  });
  fireEvent.click(
    screen.getByRole("button", { name: "编辑第 1 条原文" }),
  );
  expect(
    (
      screen.getByRole("textbox", {
        name: "原文 · 第 1 条",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe("修正した原文草稿");
  expect(
    screen.getByRole("spinbutton", { name: "条目顺序 · 第 1 条" }),
  ).toBeTruthy();
  expect(
    (
      screen.getByRole("textbox", {
        name: "译文 · 第 1 条",
      }) as HTMLTextAreaElement
    ).value,
  ).toBe("未保存的翻译");
  fireEvent.change(screen.getByRole("textbox", { name: "译文 · 第 1 条" }), {
    target: { value: "" },
  });
  expect((screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement).value).toBe("");
  expect(useWorkspace.getState().drafts[translationKey]?.content).toBe("");
});

it("retains the draft on a failed save and retries directly", async () => {
  let writes = 0;
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path) => {
      expect(path).toBe("/api/projects/project/edits");
      writes++;
      if (writes === 1)
        return new Response(
          JSON.stringify({
            error: { code: "internal_error", message: "Internal server error" },
          }),
          { status: 500 },
        );
      return receipt({
        translationRecord: { ...translation, content: "保留的草稿" },
        translations: [{ ...translation, content: "保留的草稿" }],
      });
    });
  mount();
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "保留的草稿" } });
  saveFromInput();
  await waitFor(() =>
    expect(screen.queryByText("服务出现错误，请稍后重试。")).toBeTruthy(),
  );
  expect(screen.queryByText("Internal server error")).toBeNull();
  expect(input.value).toBe("保留的草稿");
  expect(useWorkspace.getState().drafts[translationKey]?.content).toBe(
    "保留的草稿",
  );
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  saveFromInput();
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("preserves another account's draft and cache when an old save completes", async () => {
  let finish!: (value: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(
    () => new Promise<Response>((resolve) => { finish = resolve; }),
  );
  const view = mount();
  fireEvent.change(
    screen.getByRole("textbox", { name: "译文 · 第 1 条" }),
    { target: { value: "旧账号草稿" } },
  );
  saveFromInput();
  await waitFor(() => expect(finish).toBeDefined());
  act(() => {
    useWorkspace.getState().setUser({
      id: "other",
      name: "新账号",
      email: "other@example.test",
      admin: false,
      disabled: false,
      is_placeholder: false,
    });
    useWorkspace.getState().setDraft(draftKey("source", "other"), {
      content: "新账号草稿",
    });
    view.client.setQueryData(["page", "page"], {
      page,
      sources: [
        {
          ...source,
          translation: { ...translation, content: "新账号可见的译文" },
        },
      ],
    } satisfies PageDetail);
  });
  await act(async () =>
    finish(
      receipt({
        translationRecord: { ...translation, content: "旧账号草稿" },
        translations: [{ ...translation, content: "旧账号草稿" }],
      }),
    ),
  );
  expect(
    useWorkspace.getState().drafts[draftKey("source", "other")],
  ).toEqual({ content: "新账号草稿" });
  expect(
    view.client.getQueryData<PageDetail>(["page", "page"])?.sources[0]
      .translation?.content,
  ).toBe("新账号可见的译文");
});

it("submits a proof-only page save from the proof input shortcut", async () => {
  const fetch = vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (path, options) => {
      expect(path).toBe("/api/projects/project/edits");
      const body = JSON.parse(options!.body as string);
      expect(body.pages[0].entries).toEqual([
        {
          source_id: "source",
          proof: { content: "只改校对" },
        },
      ]);
      return receipt({
        proofRecord: { ...proof, content: "只改校对" },
        proofs: [{ ...proof, content: "只改校对" }],
      });
    });
  mount({ permissions: ["translation.select"] });
  fireEvent.change(
    screen.getByRole("textbox", { name: "校对正文 · 第 1 条" }),
    { target: { value: "只改校对" } },
  );
  saveFromInput("校对正文");
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("deletes an unsaved new entry only in its local draft", () => {
  const fetch = vi.spyOn(globalThis, "fetch");
  const added = { ...source, id: "new:task:item", translation: undefined };
  const view = mount({
    sourceValue: added,
    persisted: false,
  });
  act(() => {
    view.client.setQueryData<PageDetail>(["page", "page"], { page, sources: [] });
    useWorkspace.getState().setDraft(sourceDraftKey(added.id, user.id), { content: "新增原文", newSource: added });
  });
  fireEvent.click(screen.getByRole("button", { name: "删除第 1 条" }));
  expect(useWorkspace.getState().drafts[sourceDraftKey(added.id, user.id)]).toMatchObject({
    content: "新增原文", newSource: added, deleted: true,
  });
  expect(fetch).not.toHaveBeenCalled();
});

it("marks the original and target text with the project languages", () => {
  mount();
  const original = screen.getByText("原文");
  const input = screen.getByRole("textbox", {
    name: "译文 · 第 1 条",
  }) as HTMLTextAreaElement;
  expect(original.getAttribute("lang")).toBe("ja");
  expect(input.getAttribute("lang")).toBe("zh-TW");
});

it("highlights literal original terms from current drafts without changing editable or saved text", () => {
  const raw = " 前\n東京都 / 東京  ";
  const { container } = mount({ sourceValue: { ...source, raw }, matchedTerms: [{source:"東京",target:"東京"},{source:"東京都",target:"東京都"},{source:"東京",target:"東京"}] });
  const original = () => container.querySelector<HTMLElement>(".source-content")!;
  expect(original().textContent).toBe(raw);
  expect(original().lang).toBe("ja");
  expect([...original().querySelectorAll("mark")].map(mark=>mark.textContent)).toEqual(["東京都","東京"]);
  const changed = " 大阪\n東京 ";
  act(()=>useWorkspace.getState().setDraft(originalKey,{content:changed}));
  expect(original().textContent).toBe(changed);
  expect([...original().querySelectorAll("mark")].map(mark=>mark.textContent)).toEqual(["東京"]);
  fireEvent.click(screen.getByRole("button",{name:"编辑第 1 条原文"}));
  const input=screen.getByRole("textbox",{name:"原文 · 第 1 条"}) as HTMLTextAreaElement;
  expect(input.value).toBe(changed);
  expect(input.lang).toBe("ja");
  expect(container.querySelector(".source-content mark")).toBeNull();
  expect(useWorkspace.getState().drafts[originalKey].content).toBe(changed);
});

it("shows the canonical translation of the hovered longest term in its target language without altering original text", () => {
  const text = " 前\n東京都 / 東京 / 東京都  ";
  const { container } = render(<p className="source-content" lang="ja"><TermHighlightedText text={text} targetLanguage="zh-TW"
    terms={[{source:"東京",target:"東京"},{source:"東京都",target:"東京都政府"}]}/></p>);
  const original = container.querySelector(".source-content")!;
  const marks = original.querySelectorAll("mark");
  expect(original.textContent).toBe(text);
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.pointerEnter(marks[0].parentElement!);
  const tooltip = screen.getByRole("tooltip");
  expect(tooltip.textContent).toBe("東京都政府");
  expect(tooltip.parentElement).toBe(document.body);
  expect(tooltip.querySelector("[lang='zh-TW']")?.textContent).toBe("東京都政府");
  expect(marks[0].getAttribute("aria-describedby")).toBe(tooltip.id);
  expect(original.textContent).toBe(text);
  fireEvent.pointerEnter(marks[1].parentElement!);
  expect(screen.getAllByRole("tooltip")).toHaveLength(1);
  expect(screen.getByRole("tooltip").textContent).toBe("東京");
});

it("opens term translations on focus or tap and dismisses them with Escape, outside interaction or removal", () => {
  const { container, rerender } = render(<TermHighlightedText text="東京" targetLanguage="zh-CN" terms={[{source:"東京",target:""}]}/>);
  const mark = container.querySelector("mark")!;
  expect(mark.tabIndex).toBe(0);
  fireEvent.focus(mark);
  expect(screen.getByRole("tooltip").textContent).toBe("未填写译文");
  fireEvent.keyDown(mark,{key:"Escape"});
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.click(mark);
  expect(screen.getByRole("tooltip").textContent).toBe("未填写译文");
  fireEvent.pointerDown(document.body);
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.click(mark);
  rerender(<TermHighlightedText text="東京" targetLanguage="zh-CN" terms={[]}/>);
  expect(screen.queryByRole("tooltip")).toBeNull();
  expect(container.textContent).toBe("東京");
});
