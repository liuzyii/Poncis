import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { FileDetail, ProjectFile, Source } from "../lib/types";
import { FilePreview } from "./file-preview";
import { ApiError } from "../lib/api";

const file: ProjectFile = {
  id: "101", project_id: "201", parent_id: null, name: "i-0005.jpg", display_name: "i-0005", kind: "image",
  order_key: 0, active_version_id: "301", archived: false, version: 1,
};
const displayName = "i-0005";
const source: Source = {
  id: "401", file_version_id: "301", order_key: 1, content: "原文", x: 0.1, y: 0.2,
  position_type: "inside", line_break_after: null, requirement: "required", archived: false, text_version: 1, version: 1,
};
const detail: FileDetail = {
  file, versions: [{ id: "301", file_id: file.id, version_no: 1, previous_version_id: null,
    asset_id: "501", source_set_version: 1, no_text: false, created_at: null }], sources: [source],
};

beforeEach(() => {
  vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
});
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

function show(onManage?: () => void) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  client.setQueryData(["file", file.id], detail);
  client.setQueryData(["asset-url", "501", "cover"], { url: "https://preview.example.invalid/page.jpg", expires_at: new Date(Date.now() + 15 * 60_000).toISOString() });
  const onOpen = vi.fn(), fetch = vi.spyOn(globalThis, "fetch");
  const view = render(<QueryClientProvider client={client}>
    <FilePreview file={file} index={4} onOpen={onOpen} onManage={onManage} />
  </QueryClientProvider>);
  return { ...view, onOpen, fetch, client };
}

it("hides a cached preview and source count after its file access is revoked",async()=>{
 const {client}=show();
 expect(screen.getByRole("img",{name:displayName})).toBeTruthy();
 // The lazy observer can be disabled while a separate project read revokes this shared cache.
 await act(async()=>{
  await client.fetchQuery({queryKey:["file",file.id],staleTime:0,retry:false,queryFn:()=>Promise.reject(new ApiError(403,"forbidden","权限不足"))}).catch(()=>{});
 });
 await waitFor(()=>expect(screen.queryByRole("img",{name:displayName})).toBeNull());
 expect(screen.getByText("预览不可用")).toBeTruthy();
 expect(screen.queryByText("1 个条目")).toBeNull();
});

it("places the page number in the information below the image without obscuring the artwork", () => {
  const { container, fetch } = show();
  const image = screen.getByRole("button", { name: "打开 i-0005" }),
    caption = container.querySelector(".file-preview-caption") as HTMLElement;
  expect(within(image).getByRole("img", { name: displayName })).toBeTruthy();
  expect(within(image).queryByText("05")).toBeNull();
  expect(within(caption).getByText("05")).toBeTruthy();
  expect(within(caption).getByText(displayName)).toBeTruthy();
  expect(within(caption).getByText("1 个条目")).toBeTruthy();
  expect(screen.getAllByText("05")).toHaveLength(1);
  expect(image.nextElementSibling).toBe(caption);
  expect(fetch).not.toHaveBeenCalled();
});

it.each([[2000, 2872], [1200, 1200], [3600, 1200], [1000, 4000]])(
  "fits the preview container to the actual %i × %i page rather than adding letterbox space",
  async (width, height) => {
    show();
    const image = screen.getByRole("img", { name: displayName }) as HTMLImageElement;
    Object.defineProperties(image, { naturalWidth: { value: width }, naturalHeight: { value: height } });
    fireEvent.load(image);
    await waitFor(() => {
      const [ratioWidth, ratioHeight = "1"] = (image.parentElement as HTMLButtonElement).style.aspectRatio.split("/");
      expect(Number(ratioWidth) / Number(ratioHeight)).toBe(width / height);
    });
  },
);

it("keeps the preview and measured proportions after spending more than five minutes in the workbench", async () => {
  const { client, unmount } = show();
  const image = screen.getByRole("img", { name: displayName }) as HTMLImageElement;
  Object.defineProperties(image, { naturalWidth: { value: 3600 }, naturalHeight: { value: 1200 } });
  fireEvent.load(image);
  await waitFor(() => expect(image.parentElement?.style.aspectRatio).toBe("3 / 1"));
  vi.useFakeTimers();
  unmount();
  await act(async () => { await vi.advanceTimersByTimeAsync(6 * 60_000); });
  render(<QueryClientProvider client={client}><FilePreview file={file} index={4} onOpen={vi.fn()} /></QueryClientProvider>);
  expect(screen.getByRole("img", { name: displayName })).toBeTruthy();
  expect(screen.getByRole("button", { name: `打开 ${displayName}` }).style.aspectRatio).toBe("3 / 1");
  client.clear();
});

it("keeps the image and caption navigation separate from the optional file management action", () => {
  const onManage = vi.fn(), { container, onOpen, rerender } = show(onManage);
  fireEvent.click(screen.getByRole("button", { name: "打开 i-0005" }));
  fireEvent.click(within(container.querySelector(".file-preview-caption") as HTMLElement).getByRole("button", { name: /^i-0005/ }));
  expect(onOpen).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByRole("button", { name: "管理 i-0005" }));
  expect(onManage).toHaveBeenCalledOnce();
  expect(onOpen).toHaveBeenCalledTimes(2);
  // A read-only render has no management control; navigation remains available.
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  rerender(<QueryClientProvider client={client}><FilePreview file={file} index={4} onOpen={onOpen} /></QueryClientProvider>);
  expect(screen.queryByRole("button", { name: "管理 i-0005" })).toBeNull();
  expect(screen.getByRole("button", { name: "打开 i-0005" })).toBeTruthy();
});
