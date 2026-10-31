import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { FileManagement } from "./file-management";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";
import type { Page } from "../lib/types";

const page: Page = {
  id: "12",
  project_id: "8",
  name: "01.jpg",
  display_name: "01",
  kind: "image",
  order_key: 1,
  asset_id: "13",
};
const account = {
  id: "member",
  name: "成员",
  email: "member@example.test",
  admin: false,
  disabled: false,
  is_placeholder: false,
};
const onClose = vi.fn(), onChanged = vi.fn(), onRefresh = vi.fn();
const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), { status });

beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(account);
  useWorkspace.getState().setActiveTeam("team");
  vi.clearAllMocks();
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = vi.fn(() => "blob:replacement-preview");
    static revokeObjectURL = vi.fn();
  });
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    const url = String(path), method = options?.method || "GET";
    if (url === "/api/pages/12" && method === "PATCH") {
      const body = JSON.parse(options!.body as string);
      return json({ ...page, display_name: body.display_name });
    }
    if (url === "/api/pages/12" && method === "DELETE")
      return new Response(null, { status: 204 });
    if (url === "/api/projects/8/assets") return json({ id: "31" });
    if (url === "/api/pages/12/asset" && method === "PUT")
      return json({ ...page, asset_id: "31" });
    throw new Error(`Unexpected request: ${method} ${url}`);
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function mount(
  file: Page = page,
  options: { editable?: boolean; renamable?: boolean; projectFiles?: Page[] } = {},
) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  const content = (value: Page) => (
    <FileManagement
      file={value}
      projectFiles={options.projectFiles || [value]}
      {...options}
      onClose={onClose}
      onChanged={onChanged}
      onRefresh={onRefresh}
    />
  );
  const view = render(content(file), {
    wrapper: ({ children }) => (
      <QueryClientProvider client={client}>
        <NoticeProvider>{children}</NoticeProvider>
      </QueryClientProvider>
    ),
  });
  return {
    ...view,
    client,
    update: (value: Page) => view.rerender(content(value)),
  };
}

it("requires a second confirmation and cancelling preserves the name draft", () => {
  mount();
  fireEvent.change(screen.getByLabelText("显示名称"), {
    target: { value: "更名" },
  });
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  expect(screen.getByText(/共享术语表保留/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect(
    (screen.getByLabelText("显示名称") as HTMLInputElement).value,
  ).toBe("更名");
  expect(fetch).not.toHaveBeenCalled();
});

it("saves a renamed page without a version and closes after success", async () => {
  const view = mount();
  const recentKey = ["recent-projects", account.id, "team"];
  view.client.setQueryData(recentKey, []);
  fireEvent.change(screen.getByLabelText("显示名称"), {
    target: { value: "新名" },
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(view.client.getQueryState(recentKey)?.isInvalidated).toBe(true);
  expect(fetch).toHaveBeenCalledWith(
    "/api/pages/12",
    expect.objectContaining({
      method: "PATCH",
      body: JSON.stringify({ display_name: "新名" }),
    }),
  );
  const body = JSON.parse(
    (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls[0][1]!
      .body as string,
  );
  expect(body.expected_version).toBeUndefined();
  expect(onClose).toHaveBeenCalledOnce();
});

it("deletes only after confirmation and sends no expected version", async () => {
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(fetch).toHaveBeenCalledWith(
    "/api/pages/12",
    expect.objectContaining({ method: "DELETE" }),
  );
  expect(
    (fetch as unknown as ReturnType<typeof vi.fn>).mock.calls[0][0],
  ).toBe("/api/pages/12");
  expect(onClose).toHaveBeenCalledOnce();
});

it("ignores a late delete receipt after changing accounts", async () => {
  let finish!: (value: Response) => void;
  vi.mocked(fetch).mockImplementation(
    () => new Promise<Response>((resolve) => { finish = resolve; }),
  );
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() =>
    useWorkspace.getState().setUser({
      id: "other",
      name: "另一位",
      email: "other@example.test",
      admin: false,
      disabled: false,
      is_placeholder: false,
    }),
  );
  await act(async () => finish(new Response(null, { status: 204 })));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.queryByText("页面已删除。")).toBeNull();
});

it.each(["team", "unmount", "account"] as const)(
  "keeps old resource cache refresh separate from current form effects after %s changes",
  async (change) => {
    let finish!: (value: Response) => void;
    vi.mocked(fetch).mockImplementation(
      () => new Promise<Response>((resolve) => { finish = resolve; }),
    );
    const view = mount();
    const keys = [
      ["pages", page.project_id],
      ["page", page.id],
      ["progress", page.project_id],
      ["project-terms", page.project_id],
    ];
    keys.forEach((key) => view.client.setQueryData(key, { cached: true }));
    fireEvent.change(screen.getByLabelText("显示名称"), {
      target: { value: "更名" },
    });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(finish).toBeDefined());
    if (change === "unmount") view.unmount();
    else
      act(() => {
        if (change === "account")
          useWorkspace.getState().setUser({ ...account, id: "other" });
        else useWorkspace.getState().setActiveTeam("other-team");
      });
    await act(async () =>
      finish(json({ ...page, display_name: "更名" })),
    );
    for (const key of keys)
      expect(view.client.getQueryState(key)?.isInvalidated).toBe(
        change !== "account",
      );
    expect(onChanged).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
    expect(onRefresh).not.toHaveBeenCalled();
    if (change !== "unmount")
      expect(
        (screen.getByLabelText("显示名称") as HTMLInputElement).value,
      ).toBe("01");
  },
);

function selectReplacement(name = "updated.png") {
  const raw = new File(["replacement-image"], name, {
    type: "image/png",
  });
  fireEvent.change(screen.getByLabelText("更换图片"), {
    target: { files: [raw] },
  });
  return raw;
}

it("uploads the selected image only after saving and refreshes the page", async () => {
  const view = mount();
  const raw = selectReplacement();
  expect(screen.getByText("已选择：updated")).toBeTruthy();
  expect(
    screen.getByRole("img", { name: "更换图片预览" }).getAttribute("src"),
  ).toBe("blob:replacement-preview");
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.getByText("更换原稿保留现有条目、译文和校对。")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(onClose).toHaveBeenCalledOnce();
  const asset = vi
    .mocked(fetch)
    .mock.calls.find(([path]) => path === "/api/projects/8/assets")!;
  expect((asset[1]!.body as FormData).get("file")).toBe(raw);
  expect((asset[1]!.body as FormData).get("exclude_page_id")).toBe(page.id);
  expect(fetch).toHaveBeenCalledWith(
    "/api/pages/12/asset",
    expect.objectContaining({
      method: "PUT",
      body: JSON.stringify({ asset_id: "31" }),
    }),
  );
  view.unmount();
  expect(URL.revokeObjectURL).toHaveBeenCalledWith(
    "blob:replacement-preview",
  );
});

it.each(["oversized", "duplicate"] as const)(
  "rejects an %s replacement before any request",
  (reason) => {
    mount(page, {
      projectFiles: [
        page,
        { ...page, id: "other", name: "updated.png" },
      ],
    });
    const raw = new File(
      ["replacement"],
      reason === "duplicate" ? "updated.png" : "big.jpg",
      { type: "image/jpeg" },
    );
    if (reason === "oversized")
      Object.defineProperty(raw, "size", {
        value: 16 * 1024 * 1024 + 1,
      });
    fireEvent.change(screen.getByLabelText("显示名称"), {
      target: { value: "新的显示名" },
    });
    fireEvent.change(screen.getByLabelText("更换图片"), {
      target: { files: [raw] },
    });
    expect(screen.getByRole("alert").textContent).toContain(
      reason === "duplicate" ? "真实文件名重复" : "16 MB",
    );
    expect(
      screen.queryByRole("img", { name: "更换图片预览" }),
    ).toBeNull();
    expect(fetch).not.toHaveBeenCalled();
  },
);

it.each([{ editable: false }, { renamable: false }])(
  "disables replacing and renaming when page edits are unavailable: %j",
  (options) => {
    mount(page, options);
    expect(
      (screen.getByLabelText("显示名称") as HTMLInputElement).disabled,
    ).toBe(true);
    expect(
      (screen.getByLabelText("更换图片") as HTMLInputElement).disabled,
    ).toBe(true);
    expect(
      (screen.getByRole("button", { name: "保存" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    expect(fetch).not.toHaveBeenCalled();
  },
);

it("refreshes recent projects when a saved name survives a failed replacement", async () => {
  const view = mount();
  const recentKey = ["recent-projects", account.id, "team"];
  view.client.setQueryData(recentKey, []);
  selectReplacement();
  vi.mocked(fetch).mockImplementation(async (path, options) => {
    if (String(path) === "/api/pages/12" && options?.method === "PATCH")
      return json({ ...page, display_name: "新名" });
    if (String(path) === "/api/projects/8/assets")
      return json({ error: { message: "存储不可用" } }, 500);
    throw new Error(`Unexpected request: ${options?.method} ${path}`);
  });
  fireEvent.change(screen.getByLabelText("显示名称"), {
    target: { value: "新名" },
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  expect(await screen.findByText(/名称已保存，更换原稿未完成/)).toBeTruthy();
  expect(view.client.getQueryState(recentKey)?.isInvalidated).toBe(true);
  expect(onRefresh).toHaveBeenCalledOnce();
});

it("prevents closing or deleting the page while its replacement is uploading", async () => {
  mount();
  selectReplacement();
  let finish!: (value: Response) => void;
  vi.mocked(fetch).mockImplementation(async (path) =>
    String(path) === "/api/projects/8/assets"
      ? new Promise<Response>((resolve) => { finish = resolve; })
      : json({ ...page, asset_id: "31" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  expect(
    (screen.getByRole("button", { name: "删除页面" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  expect(
    (screen.getByLabelText("更换图片") as HTMLInputElement).disabled,
  ).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "关闭弹窗" }));
  expect(onClose).not.toHaveBeenCalled();
  await act(async () => finish(json({ id: "31" })));
  await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
  expect(onClose).toHaveBeenCalledOnce();
});

it("cancels an old upload when the file changes without closing the new form", async () => {
  const view = mount();
  selectReplacement();
  let finish!: (value: Response) => void;
  let signal!: AbortSignal;
  vi.mocked(fetch).mockImplementation(async (_path, options) => {
    signal = options?.signal as AbortSignal;
    return new Promise<Response>((resolve) => { finish = resolve; });
  });
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(finish).toBeDefined());
  view.update({
    ...page,
    id: "14",
    name: "02.jpg",
    display_name: "02",
  });
  expect(signal.aborted).toBe(true);
  await act(async () => finish(json({ id: "31" })));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(
    (screen.getByLabelText("显示名称") as HTMLInputElement).value,
  ).toBe("02");
  expect(screen.queryByText("已选择：updated")).toBeNull();
});

it("offers replacing and renaming only for image pages", () => {
  mount({ ...page, kind: "text", asset_id: null });
  expect(screen.queryByLabelText("更换图片")).toBeNull();
  expect(screen.getByLabelText("显示名称")).toBeTruthy();
});

it("follows a remote rename while clean without turning the old name into a write", () => {
  const view = mount();
  view.update({ ...page, display_name: "远端新名称" });
  expect(
    (screen.getByLabelText("显示名称") as HTMLInputElement).value,
  ).toBe("远端新名称");
  expect(
    (screen.getByRole("button", { name: "保存" }) as HTMLButtonElement)
      .disabled,
  ).toBe(true);
  expect(fetch).not.toHaveBeenCalled();
});

it("restores a name draft after remount and clears it only on explicit close", () => {
  const first = mount();
  fireEvent.change(screen.getByLabelText("显示名称"), {
    target: { value: "尚未保存的名称" },
  });
  first.unmount();
  const second = mount();
  expect(
    (screen.getByLabelText("显示名称") as HTMLInputElement).value,
  ).toBe("尚未保存的名称");
  fireEvent.click(screen.getByRole("button", { name: "关闭弹窗" }));
  second.unmount();
  mount();
  expect(
    (screen.getByLabelText("显示名称") as HTMLInputElement).value,
  ).toBe(page.display_name);
  expect(fetch).not.toHaveBeenCalled();
});
