import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NoticeProvider } from "./ui";
import { FileManagement } from "./file-management";
import { useWorkspace } from "../lib/store";
import type { ProjectFile } from "../lib/types";

const page: ProjectFile = {
  id: "12", project_id: "8", parent_id: null, name: "01.jpg", kind: "image",
  order_key: 1, active_version_id: "13", archived: false, version: 3,
};
const onClose = vi.fn(), onChanged = vi.fn(), onRefresh = vi.fn();
beforeEach(() => {
  useWorkspace.getState().reset();
  vi.clearAllMocks();
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 204 }));
});
afterEach(() => vi.restoreAllMocks());
function mount(file = page) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const content = (value: ProjectFile) => <FileManagement file={value}
    onClose={onClose} onChanged={onChanged} onRefresh={onRefresh} />;
  const view = render(content(file), { wrapper: ({ children }) => (
    <QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>
  ) });
  return { ...view, client, update: (value: ProjectFile) => view.rerender(content(value)) };
}

it("requires a second confirmation and cancelling preserves the name draft without a request", () => {
  mount();
  expect(screen.queryByText("归档文件")).toBeNull();
  fireEvent.change(screen.getByLabelText("文件名称"), { target: { value: "更名.jpg" } });
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  expect(screen.getByText(/共享术语表保留/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  expect((screen.getByLabelText("文件名称") as HTMLInputElement).value).toBe("更名.jpg");
  expect(fetch).not.toHaveBeenCalled();
});

it("deletes the confirmed page with its version and refreshes only on success", async () => {
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  expect(fetch).toHaveBeenCalledWith("/api/files/12?expected_version=3", expect.objectContaining({ method: "DELETE" }));
  expect(onClose).toHaveBeenCalledTimes(1);
});

it("keeps rename separate from deletion and never submits an archive flag", async () => {
  mount();
  fireEvent.change(screen.getByLabelText("文件名称"), { target: { value: "新名.jpg" } });
  fireEvent.click(screen.getByRole("button", { name: "保存名称" }));
  await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
  expect(fetch).toHaveBeenCalledWith("/api/files/12", expect.objectContaining({
    method: "PATCH", body: JSON.stringify({ expected_version: 3, name: "新名.jpg" }),
  }));
});

it("blocks a stale confirmation and requires confirming the refreshed file again", async () => {
  const view = mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  view.update({ ...page, version: 4 });
  expect((screen.getByRole("button", { name: "确认删除" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", { name: "取消" }));
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledWith("/api/files/12?expected_version=4", expect.anything()));
});

it("leaves the confirmation open on a server conflict and refreshes the file", async () => {
  vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({ error: { code: "conflict", message: "changed" } }), { status: 409 }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(onRefresh).toHaveBeenCalledTimes(1));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.getByRole("button", { name: "取消" })).toBeTruthy();
});

it("explains that a folder must be empty before it can be deleted", () => {
  mount({ ...page, kind: "folder", active_version_id: null });
  fireEvent.click(screen.getByRole("button", { name: "删除文件夹" }));
  expect(screen.getByText(/只能删除空文件夹/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
});

it("does not close or refresh a different file when an earlier rename finishes", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount();
  fireEvent.change(screen.getByLabelText("文件名称"), { target: { value: "更名.jpg" } });
  fireEvent.click(screen.getByRole("button", { name: "保存名称" }));
  await waitFor(() => expect(finish).toBeDefined());
  view.update({ ...page, id: "14", name: "02.jpg" });
  await act(async () => finish(new Response(null, { status: 204 })));
  expect((screen.getByLabelText("文件名称") as HTMLInputElement).value).toBe("02.jpg");
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
});

it("ignores a late delete receipt after changing accounts", async () => {
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  mount();
  fireEvent.click(screen.getByRole("button", { name: "删除页面" }));
  fireEvent.click(screen.getByRole("button", { name: "确认删除" }));
  await waitFor(() => expect(finish).toBeDefined());
  act(() => useWorkspace.getState().setUser({ id: "other", name: "另一个成员", email: "other@example.test", admin: false, disabled: false, is_placeholder: false }));
  await act(async () => finish(new Response(null, { status: 204 })));
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(screen.queryByText("页面已删除。")).toBeNull();
});

it.each(["team", "unmount", "account"])("keeps old resource cache refresh separate from current form effects after %s changes", async change => {
  const account = { id: "member", name: "成员", email: "member@example.test", admin: false, disabled: false, is_placeholder: false };
  useWorkspace.getState().setUser(account);
  useWorkspace.getState().setActiveTeam("team");
  let finish!: (response: Response) => void;
  vi.mocked(fetch).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount();
  const keys = [["files", page.project_id], ["file", page.id], ["progress", page.project_id], ["project-terms", page.project_id]];
  keys.forEach(key => view.client.setQueryData(key, { cached: true }));
  fireEvent.change(screen.getByLabelText("文件名称"), { target: { value: "更名.jpg" } });
  fireEvent.click(screen.getByRole("button", { name: "保存名称" }));
  await waitFor(() => expect(finish).toBeDefined());
  if (change === "unmount") view.unmount();
  else act(() => {
    if (change === "account") useWorkspace.getState().setUser({ ...account, id: "other" });
    else useWorkspace.getState().setActiveTeam("other-team");
  });
  await act(async () => finish(new Response(null, { status: 204 })));
  if (change !== "account") await waitFor(() => expect(view.client.getQueryState(keys[0])?.isInvalidated).toBe(true));
  for (const key of keys) expect(view.client.getQueryState(key)?.isInvalidated).toBe(change !== "account");
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();
  expect(onRefresh).not.toHaveBeenCalled();
  if (change !== "unmount") expect((screen.getByLabelText("文件名称") as HTMLInputElement).value).toBe(page.name);
});
