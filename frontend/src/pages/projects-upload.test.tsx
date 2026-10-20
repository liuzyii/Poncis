import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Page, Progress, ProjectDetail, ProjectSet } from "../lib/types";
import { useWorkspace } from "../lib/store";
import { NoticeProvider } from "../components/ui";
import { ProjectPage } from "./projects";

const navigate = vi.hoisted(() => vi.fn());
vi.mock("@tanstack/react-router", () => ({
  useParams: () => ({ projectId: "101" }),
  useNavigate: () => navigate,
  Link: ({ to, params, search, children, ...props }: {
    to: string;
    params?: Record<string, string>;
    search?: Record<string, string>;
    children?: React.ReactNode;
  }) => (
    <a {...props} href={Object.entries(params || {}).reduce(
      (url, [key, value]) => url.replace(`$${key}`, String(value)),
      to,
    ) + (search ? `?${new URLSearchParams(search)}` : "")}>{children}</a>
  ),
}));
vi.mock("../lib/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/queries")>()),
  useCollaboration: () => false,
}));
vi.mock("../components/file-preview", () => ({
  FilePreview: ({ file }: { file: Page }) => <div>{file.display_name}</div>,
}));
vi.mock("../components/tasks", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../components/tasks")>()),
  PrefillButton: () => null,
  ExportDialog: () => null,
}));

const work: ProjectSet = {
  id: "201",
  team_id: "301",
  name: "示例作品",
  description: "",
  source_language: "ja",
  target_language: "zh-TW",
  version: 1,
};
const chapter: ProjectDetail = {
  project: {
    id: "101",
    project_set_id: work.id,
    team_id: work.team_id,
    name: "第340话",
    description: "",
    source_language: "ja",
    status: "active",
    created_at: "",
    version: 1,
  },
  project_set: work,
  permissions: ["project.read", "file.read", "file.edit", "source.edit"],
};
const existing: Page = {
  id: "401",
  project_id: "101",
  name: "old.jpg",
  display_name: "old",
  kind: "image",
  order_key: 41,
  asset_id: "501",
};
const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status });

beforeEach(() => {
  sessionStorage.clear();
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({
    id: "601",
    name: "成员",
    email: "member@example.invalid",
    admin: false,
    disabled: false,
    is_placeholder: false,
  });
  useWorkspace.getState().setActiveTeam(work.team_id);
  navigate.mockReset();
});
afterEach(() => vi.restoreAllMocks());

function mount() {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });
  return {
    ...render(
      <QueryClientProvider client={client}>
        <NoticeProvider><ProjectPage /></NoticeProvider>
      </QueryClientProvider>,
    ),
    client,
  };
}

function requests({
  initial = [existing],
  pageFailures = new Set<string>(),
  progress,
  assetGate,
}: {
  initial?: Page[];
  pageFailures?: Set<string>;
  progress?: Progress;
  assetGate?: (raw: File) => Promise<Response> | undefined;
} = {}) {
  const pages = [...initial];
  const created: string[] = [];
  const sourceBodies: unknown[] = [];
  const pageWrites: unknown[] = [];
  let assetId = 700;
  let pageId = 800 + initial.length;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(
    async (path, options) => {
      const url = String(path), method = options?.method || "GET";
      if (url === "/api/projects/101") return json(chapter);
      if (url.startsWith("/api/projects/101/pages") && method === "GET")
        return json(pages);
      if (url === "/api/projects/101/pages" && method === "POST") {
        const body = JSON.parse(options?.body as string);
        pageWrites.push(body);
        if (pageFailures.delete(body.name))
          return json(
            { error: { message: "服务暂时不可用" } },
            500,
          );
        const page: Page = {
          id: String(pageId++),
          project_id: "101",
          name: body.name,
          display_name: body.name.slice(0, body.name.lastIndexOf(".")),
          kind: body.kind,
          order_key: body.order_key,
          asset_id: null,
        };
        pages.push(page);
        created.push(page.id);
        return json(page);
      }
      if (url === "/api/projects/101/assets") {
        const raw = (options?.body as FormData).get("file") as File;
        const gated = assetGate?.(raw);
        if (gated) return gated;
        return json({ id: String(assetId++) });
      }
      if (/^\/api\/pages\/\d+\/asset$/.test(url) && method === "PUT") {
        const body = JSON.parse(options?.body as string);
        const page = pages.find(
          (value) => `/api/pages/${value.id}/asset` === url,
        )!;
        page.asset_id = body.asset_id;
        return json(page);
      }
      if (/^\/api\/pages\/\d+\/sources$/.test(url) && method === "POST") {
        sourceBodies.push(JSON.parse(options?.body as string));
        return json({
          id: String(sourceBodies.length),
          page_id: url.split("/")[3],
        });
      }
      if (url.startsWith("/api/projects/101/progress"))
        return json(
          progress || {
            required_count: 0,
            translated_count: 0,
            proofread_count: 0,
          },
        );
      throw new Error(`Unexpected request: ${method} ${url}`);
    },
  );
  return { fetch, pages, created, sourceBodies, pageWrites };
}

async function select(files: File[]) {
  const input = await screen.findByLabelText("选择上传文件");
  fireEvent.change(input, { target: { files } });
}

it("retains the shared multiple-file picker and upload tooltip", async () => {
  requests();
  mount();
  await screen.findByText("old");
  const button = screen.getByRole("button", { name: "上传" });
  const picker = screen.getByLabelText("选择上传文件") as HTMLInputElement;
  const tooltip = document.getElementById(
    button.getAttribute("aria-describedby")!,
  );
  expect(tooltip?.getAttribute("role")).toBe("tooltip");
  expect(tooltip?.textContent).toContain("单张 ≤16 MB");
  expect(tooltip?.textContent).toContain("TXT");
  expect(picker.multiple).toBe(true);
  const open = vi.spyOn(picker, "click");
  fireEvent.click(button);
  expect(open).toHaveBeenCalledOnce();
});

it("uploads an image page by creating the page and binding its asset", async () => {
  const { fetch, pages, created } = requests();
  mount();
  await screen.findByText("old");
  await select([
    new File(["jpeg"], "page1.jpg", { type: "image/jpeg" }),
  ]);
  await waitFor(() => expect(pages).toHaveLength(2));
  expect(created).toEqual(["801"]);
  expect(fetch).toHaveBeenCalledWith(
    "/api/projects/101/pages",
    expect.objectContaining({
      method: "POST",
      body: JSON.stringify({
        name: "page1.jpg",
        kind: "image",
        order_key: 42,
      }),
    }),
  );
  const asset = vi
    .mocked(fetch)
    .mock.calls.find(([path]) => path === "/api/projects/101/assets")!;
  expect((asset[1]!.body as FormData).get("exclude_page_id")).toBe("801");
  expect(fetch).toHaveBeenCalledWith(
    "/api/pages/801/asset",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ asset_id: "700" }),
    }),
  );
  expect(fetch.mock.calls.some(([path]) => String(path).includes("/versions"))).toBe(false);
});

it("imports each text line as an entry with its original line ending", async () => {
  const { fetch, sourceBodies } = requests();
  mount();
  await screen.findByText("old");
  await select([
    new File(["第一行\n第二行"], "story.txt", { type: "text/plain" }),
  ]);
  await waitFor(() => expect(sourceBodies).toHaveLength(2));
  expect(sourceBodies).toEqual([
    { raw: "第一行\n", order: 1 },
    { raw: "第二行", order: 2 },
  ]);
  expect(fetch.mock.calls.some(([path]) => path === "/api/projects/101/assets")).toBe(true);
  expect(fetch).toHaveBeenCalledWith(
    "/api/pages/801/asset",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ asset_id: "700" }),
    }),
  );
});

it("assigns natural page order after the greatest existing order", async () => {
  const { pages, pageWrites } = requests();
  mount();
  await screen.findByText("old");
  await select([
    new File(["jpeg"], "page10.jpg", { type: "image/jpeg" }),
    new File(["jpeg"], "page2.jpg", { type: "image/jpeg" }),
  ]);
  await waitFor(() => expect(pages).toHaveLength(3));
  expect(pageWrites).toEqual([
    { name: "page2.jpg", kind: "image", order_key: 42 },
    { name: "page10.jpg", kind: "image", order_key: 43 },
  ]);
});

it("continues after one page creation fails and retries only the failed file", async () => {
  const { fetch, pageWrites } = requests({
    initial: [],
    pageFailures: new Set(["01-failed.jpg"]),
  });
  const { client } = mount();
  const recentKey = ["recent-projects", "601", work.team_id];
  client.setQueryData(recentKey, []);
  await screen.findByText("暂无文件");
  await select([
    new File(["jpeg"], "01-failed.jpg", { type: "image/jpeg" }),
    new File(["jpeg"], "02-good.jpg", { type: "image/jpeg" }),
  ]);
  const report = await screen.findByRole("region", { name: "上传结果" });
  expect(report.textContent).toContain("已上传 1 / 2 个文件。");
  expect(client.getQueryState(recentKey)?.isInvalidated).toBe(true);
  expect(report.textContent).toContain(
    "01-failed.jpg：服务出现错误，请稍后重试。",
  );
  expect(pageWrites.map((body) => (body as { name: string }).name)).toEqual([
    "01-failed.jpg",
    "02-good.jpg",
  ]);
  fireEvent.click(
    within(report).getByRole("button", { name: "重试未完成文件 (1)" }),
  );
  await screen.findByText("1 个文件已放进项目。");
  expect(
    pageWrites.map((body) => (body as { name: string }).name),
  ).toEqual(["01-failed.jpg", "02-good.jpg", "01-failed.jpg"]);
  expect(
    (pageWrites[2] as { order_key: number }).order_key,
  ).toBe(0);
  expect(fetch.mock.calls.some(([path]) => path === "/api/projects/101/assets")).toBe(true);
  expect(screen.queryByRole("region", { name: "上传结果" })).toBeNull();
});

it("cancels the active upload and retains the untouched file for retry", async () => {
  let finish!: (value: Response) => void;
  let firstAsset = true;
  const { fetch } = requests({
    initial: [],
    assetGate: () => {
      if (!firstAsset) return undefined;
      firstAsset = false;
      return new Promise<Response>((resolve) => { finish = resolve; });
    },
  });
  mount();
  await screen.findByText("暂无文件");
  await select([
    new File(["image"], "01.jpg", { type: "image/jpeg" }),
    new File(["image"], "02.jpg", { type: "image/jpeg" }),
  ]);
  await waitFor(() => expect(finish).toBeDefined());
  fireEvent.click(screen.getByRole("button", { name: "取消上传" }));
  const asset = vi
    .mocked(fetch)
    .mock.calls.find(([path]) => path === "/api/projects/101/assets")!;
  expect((asset[1]?.signal as AbortSignal).aborted).toBe(true);
  await act(async () => finish(json({ id: "777" })));
  const report = await screen.findByRole("region", { name: "上传结果" });
  expect(report.textContent).toContain("上传已停止。");
  expect(report.textContent).toContain("02.jpg：尚未上传");
  const retry = within(report).getByRole("button", {
    name: "重试未完成文件 (1)",
  });
  await waitFor(() => expect((retry as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(retry);
  expect(
    await screen.findByText("已上传 1 / 1 个文件。"),
  ).toBeTruthy();
  expect(screen.getAllByText("02").length).toBeGreaterThan(0);
});

it("leaves a partially imported text page for review after a later line fails", async () => {
  const { fetch } = requests({ initial: [] });
  const base = fetch.getMockImplementation()!;
  let sources = 0;
  fetch.mockImplementation(async (path, options) => {
    if (/^\/api\/pages\/\d+\/sources$/.test(String(path))) {
      sources++;
      return sources === 2
        ? json({ error: { message: "原文导入失败" } }, 500)
        : json({ id: "902" });
    }
    return base(path, options);
  });
  mount();
  await screen.findByText("暂无文件");
  const raw = new File(["第一行\n第二行"], "story.txt", {
    type: "text/plain",
  });
  await select([raw]);
  const report = await screen.findByRole("region", { name: "上传结果" });
  expect(report.textContent).toContain("已导入 1 / 2 行");
  expect(report.textContent).toContain("页面已创建，请打开页面核对已导入内容");
  expect(
    fetch.mock.calls.some(
      ([path, options]) =>
        String(path).startsWith("/api/pages/801") &&
        options?.method === "DELETE",
    ),
  ).toBe(false);
  expect(screen.getAllByText("story").length).toBeGreaterThan(0);
});

it("aborts a pending upload after changing accounts", async () => {
  let finish!: (value: Response) => void;
  const { fetch } = requests({
    assetGate: () =>
      new Promise<Response>((resolve) => { finish = resolve; }),
  });
  mount();
  await screen.findByText("old");
  await select([
    new File(["jpeg"], "page1.jpg", { type: "image/jpeg" }),
  ]);
  await waitFor(() => expect(finish).toBeDefined());
  const assetRequest = fetch.mock.calls.find(
    ([path]) => path === "/api/projects/101/assets",
  )!;
  act(() =>
    useWorkspace.getState().setUser({
      id: "other",
      name: "新账号",
      email: "other@example.test",
      admin: false,
      disabled: false,
      is_placeholder: false,
    }),
  );
  expect((assetRequest[1]?.signal as AbortSignal).aborted).toBe(true);
  await act(async () => finish(json({ id: "777" })));
  expect(screen.queryByText("1 个文件已放进项目。")).toBeNull();
});

it("stops a same-account new-identity upload before the next file and hides the old session's feedback", async () => {
  let finish!: (value: Response) => void;
  const { fetch, created } = requests({
    initial: [],
    assetGate: () =>
      new Promise<Response>((resolve) => { finish = resolve; }),
  });
  mount();
  await screen.findByText("暂无文件");
  await select([
    new File(["jpeg"], "01.jpg", { type: "image/jpeg" }),
    new File(["jpeg"], "02.jpg", { type: "image/jpeg" }),
  ]);
  await waitFor(() => expect(finish).toBeDefined());
  const assetRequest = fetch.mock.calls.find(
    ([path]) => path === "/api/projects/101/assets",
  )!;
  act(() =>
    useWorkspace.setState((state) => ({
      identityVersion: state.identityVersion + 1,
    })),
  );
  expect((assetRequest[1]?.signal as AbortSignal).aborted).toBe(true);
  await act(async () => finish(json({ id: "777" })));
  expect(created).toEqual(["800"]);
  expect(screen.queryByText("1 个文件已放进项目。")).toBeNull();
  expect(screen.queryByText(/正在上传/)).toBeNull();
  expect(screen.queryByRole("region", { name: "上传结果" })).toBeNull();
});

it.each(["oversized", "existing", "page-limit", "invalid-text"] as const)(
  "rejects the entire %s batch before creating any page or asset",
  async (reason) => {
    const initial =
      reason === "page-limit"
        ? Array.from({ length: 256 }, (_, index) => ({
            ...existing,
            id: String(index),
            name: `${index}.jpg`,
            display_name: String(index),
          }))
        : [existing];
    const { fetch } = requests({ initial });
    mount();
    await screen.findByText(
      reason === "page-limit" ? "255" : "old",
    );
    const good = new File(["image"], "new.jpg", {
      type: "image/jpeg",
    });
    const second =
      reason === "existing"
        ? new File(["image"], "old.jpg", { type: "image/jpeg" })
        : reason === "invalid-text"
          ? new File(["text"], "bad.txt", { type: "text/plain" })
          : new File(["image"], "other.jpg", { type: "image/jpeg" });
    if (reason === "oversized")
      Object.defineProperty(second, "size", {
        value: 16 * 1024 * 1024 + 1,
      });
    if (reason === "invalid-text")
      Object.defineProperty(second, "arrayBuffer", {
        value: async () => new Uint8Array([0xff]).buffer,
      });
    await select([good, second]);
    expect(await screen.findByText(/本次上传未开始/)).toBeTruthy();
    expect(
      fetch.mock.calls.filter(([, options]) => options?.method === "POST"),
    ).toHaveLength(0);
    expect(screen.queryByText(/正在上传/)).toBeNull();
  },
);
