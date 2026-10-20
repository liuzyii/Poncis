import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { TranslationCard } from "../components/translation-editor";
import { useWorkspace, type PageDraftScope } from "../lib/store";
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
const source: Source = {
  id: "source",
  page_id: "page",
  order: 1,
  raw: "原文",
  x: 0.2,
  y: 0.3,
  position_type: "inside",
  translation,
};
const proof: Proof = {
  id: "proof",
  source_id: "source",
  content: "已校对正文",
  created_by: "member",
  creator_name: "成员",
  created_at: null,
};
const scope: PageDraftScope = {
  userId: "member",
  teamId: "team",
  projectId: "project",
  pageId: "page",
  sourceIds: ["source"],
};
function mount(value: Source = source, stage: "translation" | "proofread" = "translation") {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData<PageDetail>(["page", "page"], { page, sources: [value] });
  const onRefresh = vi.fn();
  const view = render(
    <QueryClientProvider client={client}>
      <TranslationCard
        source={value}
        number={1}
        editable
        permissions={["source.edit", "translation.edit"]}
        stage={stage}
        fileKind="image"
        scope={scope}
        onRefresh={onRefresh}
      />
    </QueryClientProvider>,
  );
  return { ...view, client, onRefresh };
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

it("saves an edited translation through the page transaction without versions or request keys", async () => {
  const value = { ...source, translation };
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    expect(path).toBe("/api/projects/project/edits");
    const body = JSON.parse(options!.body as string);
    expect(body).toEqual({
      pages: [
        {
          page_id: "page",
          entries: [
            {
              source_id: "source",
              translation: { content: "新译文" },
            },
          ],
        },
      ],
    });
    expect(body.request_key).toBeUndefined();
    expect(body.pages[0].source_set_version).toBeUndefined();
    expect(body.pages[0].entries[0].translation.expected_version).toBeUndefined();
    return new Response(
      JSON.stringify({
        pages: [
          {
            page_id: "page",
            sources: [{ ...value, translation: { ...translation, content: "新译文" } }],
            translations: [{ ...translation, content: "新译文" }],
            source_ids: {},
          },
        ],
      }),
    );
  });
  mount(value);
  const input = screen.getByRole("textbox", { name: "译文 · 第 1 条" }) as HTMLTextAreaElement;
  fireEvent.change(input, { target: { value: "新译文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await waitFor(() => expect(useWorkspace.getState().drafts).toEqual({}));
});

it("shows the embedded proof text read-only instead of the editable translation", () => {
  mount({ ...source, proof }, "proofread");
  const input = screen.getByRole("textbox", { name: "校对正文 · 第 1 条" }) as HTMLTextAreaElement;
  expect(input.value).toBe(proof.content);
  expect(input.disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
});
