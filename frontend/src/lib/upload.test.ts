import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "./store";
import type { ProjectFile } from "./types";
import { sortUploadFiles, uploadDisplayName, uploadVersion, replaceImage } from "./upload";

const page: ProjectFile = { id: "21", project_id: "11", parent_id: null, name: "page.txt", display_name: "page", kind: "text", order_key: 0, active_version_id: null, archived: false, version: 3 };
beforeEach(() => useWorkspace.getState().reset());
afterEach(() => vi.restoreAllMocks());

it("sorts comic pages naturally without mutating the browser selection", () => {
  const selected = [new File(["x"], "i-10.jpg"), new File(["x"], "i-2.jpg"), new File(["x"], "i-1.jpg")];
  expect(sortUploadFiles(selected).map(file => file.name)).toEqual(["i-1.jpg", "i-2.jpg", "i-10.jpg"]);
  expect(selected.map(file => file.name)).toEqual(["i-10.jpg", "i-2.jpg", "i-1.jpg"]);
});

it.each(["empty", "oversized"])("rejects an %s original before any asset or version write", async kind => {
  const raw = new File(kind === "empty" ? [] : ["x"], "page.jpg", { type: "image/jpeg" });
  if (kind === "oversized") Object.defineProperty(raw, "size", { value: 32 * 1024 * 1024 + 1 });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadVersion("11", { ...page, kind: "image" }, raw, false)).rejects.toThrow(kind === "empty" ? "空文件" : "32 MiB");
  expect(fetch).not.toHaveBeenCalled();
});

it("validates UTF-8 text before storing the asset or creating a version", async () => {
  const raw = new File(["x"], "page.txt", { type: "text/plain" });
  Object.defineProperty(raw, "arrayBuffer", { value: () => Promise.resolve(new Uint8Array([0xff]).buffer) });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadVersion("11", page, raw, true)).rejects.toThrow("UTF-8");
  expect(fetch).not.toHaveBeenCalled();
});

it("reports exactly how much text was imported when a later source fails without replaying the saved original", async () => {
  const raw = new File(["one\ntwo\nthree"], "page.txt", { type: "text/plain" });
  Object.defineProperty(raw, "arrayBuffer", { value: () => Promise.resolve(new TextEncoder().encode("one\ntwo\nthree").buffer) });
  let sources = 0;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/projects/11/assets") {
      expect(new Headers(options?.headers).get("Idempotency-Key")).toBeTruthy();
      expect((options?.body as FormData).get("file")).toBe(raw);
      return new Response('{"id":"31"}');
    }
    if (path === "/api/files/21/versions") {
      expect(JSON.parse(options?.body as string)).toEqual({ asset_id: "31", expected_version: 3 });
      return new Response('{"id":"41"}');
    }
    if (path === "/api/file-versions/41/sources") {
      sources++;
      return sources === 1 ? new Response('{"id":"51"}') : new Response('{"error":{"message":"原文导入失败"}}', { status: 500 });
    }
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  await expect(uploadVersion("11", page, raw, true)).rejects.toThrow("原稿已保存，已导入 1 / 3 行。原文导入失败");
  expect(fetch).toHaveBeenCalledTimes(4);
  expect(sources).toBe(2);
});
it("does not start an upload after its context is cancelled while reading text", async () => {
  const controller = new AbortController();
  const raw = new File(["one"], "page.txt");
  Object.defineProperty(raw, "arrayBuffer", { value: async () => {
    controller.abort();
    return new TextEncoder().encode("one").buffer;
  } });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadVersion("11", page, raw, true, controller.signal)).rejects.toMatchObject({ name: "AbortError" });
  expect(fetch).not.toHaveBeenCalled();
});
it.each(["asset", "version", "source"])("stops the remaining upload steps after cancellation during %s", async (step) => {
  const controller = new AbortController();
  const raw = new File(["one\ntwo"], "page.txt");
  Object.defineProperty(raw, "arrayBuffer", { value: async () => new TextEncoder().encode("one\ntwo").buffer });
  const expectedCalls = step === "asset" ? 1 : step === "version" ? 2 : 3;
  let calls = 0;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (_path, options) => {
    expect(options?.signal).toBe(controller.signal);
    if (++calls === expectedCalls) controller.abort();
    return new Response(JSON.stringify({ id: calls === 1 ? "31" : "41" }));
  });
  await expect(uploadVersion("11", page, raw, true, controller.signal)).rejects.toMatchObject({ name: "AbortError" });
  expect(fetch).toHaveBeenCalledTimes(expectedCalls);
});

it.each([
  ["01.jpg", "01"], ["01.original.PNG", "01.original"], ["no-extension", "no-extension"],
  [".env", ".env"], ["尾随点.", "尾随点."], ["long.custom-extension", "long"],
])("shows a local upload %s without its extension", (name, expected) => {
  expect(uploadDisplayName(name)).toBe(expected);
});

it("replaces the current image through its dedicated endpoint while preserving the page version identity", async () => {
 const image: ProjectFile = { ...page, kind:"image", active_version_id:"41" }, raw = new File(["image"],"new.png",{type:"image/png"});
 const requests: {path:string;method:string|undefined}[] = [];
 vi.spyOn(globalThis,"fetch").mockImplementation(async(path,options)=>{
  requests.push({path:String(path),method:options?.method});
  if(path==="/api/projects/11/assets")return new Response('{"id":"31"}');
  expect(JSON.parse(options!.body as string)).toEqual({asset_id:"31",expected_version:3});
  return new Response('{"id":"41","asset_id":"31","source_set_version":2}');
 });
 expect(await replaceImage("11",image,raw)).toMatchObject({id:"41",asset_id:"31",source_set_version:2});
 expect(requests).toEqual([{path:"/api/projects/11/assets",method:"POST"},{path:"/api/files/21/image",method:"PUT"}]);
});
