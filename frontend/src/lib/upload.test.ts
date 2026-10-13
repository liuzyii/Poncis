import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useWorkspace } from "./store";
import type { ProjectFile } from "./types";
import { maxImageBytes, sortUploadFiles, uploadDisplayName, uploadVersion, replaceImage, uploadKind, validateUploadBatch, validateUploadFile, validateUploadName } from "./upload";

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
  if (kind === "oversized") Object.defineProperty(raw, "size", { value: maxImageBytes + 1 });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadVersion("11", { ...page, kind: "image" }, raw, false)).rejects.toThrow(kind === "empty" ? "空文件" : "16 MB");
  expect(fetch).not.toHaveBeenCalled();
});

it("accepts the 16 MB image boundary and keeps the existing 32 MiB text limit", () => {
  const image = new File(["image"], "page.jpg", { type: "image/jpeg" });
  Object.defineProperty(image, "size", { value: maxImageBytes });
  expect(() => validateUploadFile(image)).not.toThrow();
  const text = new File(["text"], "page.txt", { type: "text/plain" });
  Object.defineProperty(text, "size", { value: 32 * 1024 * 1024 });
  expect(() => validateUploadFile(text)).not.toThrow();
});

it.each(["jpg", "jpeg", "png", "bmp", "gif", "webp"])("recognizes %s without browser MIME and applies image constraints", extension => {
  const raw = new File(["image bytes checked by server"], `page.${extension.toUpperCase()}`);
  expect(uploadKind(raw)).toBe("image");
  expect(() => validateUploadFile(raw, "image")).not.toThrow();
  Object.defineProperty(raw, "size", { value: maxImageBytes + 1 });
  expect(() => validateUploadFile(raw)).toThrow("16 MB");
});

it.each(["tif", "tiff", "heic", "heif", "avif", "svg"])("rejects an unsupported %s image before writing a page, even without browser MIME", extension => {
  const raw = new File(["unsupported image"], `page.${extension}`);
  expect(uploadKind(raw)).toBe("image");
  expect(() => validateUploadFile(raw)).toThrow("图片仅支持 JPG/JPEG、PNG、GIF、WebP、BMP");
});

it("checks exact real names across folders while allowing replacement of the same file", () => {
  const existing = [{ ...page, parent_id: "folder", display_name: "用户改名" }];
  expect(() => validateUploadName("page.txt", existing)).toThrow("真实文件名重复");
  expect(() => validateUploadName("page.txt", existing, page.id)).not.toThrow();
  expect(() => validateUploadName("Page.txt", existing)).not.toThrow();
  expect(() => validateUploadName("page.txt", [{ ...page, archived: true }])).not.toThrow();
  expect(() => validateUploadName("page.txt", [{ ...page, kind: "folder" }])).not.toThrow();
});

it("counts only active image and text pages and checks duplicate names within a selection", () => {
  const existing = Array.from({ length: 255 }, (_, index) => ({ ...page, id: String(index), name: `${index}.txt` }));
  existing.push({ ...page, id: "folder", name: "folder", kind: "folder" }, { ...page, id: "old", name: "old.txt", archived: true });
  const raw = new File(["image"], "new.jpg", { type: "image/jpeg" });
  expect(() => validateUploadBatch([raw], existing)).not.toThrow();
  expect(() => validateUploadBatch([raw, new File(["image"], "extra.jpg", { type: "image/jpeg" })], existing)).toThrow("当前有 255 个");
  expect(() => validateUploadBatch([raw, raw], [])).toThrow("多个名为“new.jpg”");
});

it("validates UTF-8 text before storing the asset or creating a version", async () => {
  const raw = new File(["x"], "page.txt", { type: "text/plain" });
  Object.defineProperty(raw, "arrayBuffer", { value: () => Promise.resolve(new Uint8Array([0xff]).buffer) });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadVersion("11", page, raw, true)).rejects.toThrow("UTF-8");
  expect(fetch).not.toHaveBeenCalled();
});

it.each([undefined, "internal_error"])("reports partial text import progress and a safe recovery action for %s failures without replaying the saved original", async code => {
  const raw = new File(["one\ntwo\nthree"], "page.txt", { type: "text/plain" });
  Object.defineProperty(raw, "arrayBuffer", { value: () => Promise.resolve(new TextEncoder().encode("one\ntwo\nthree").buffer) });
  let sources = 0;
  const fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    if (path === "/api/projects/11/assets") {
      expect(new Headers(options?.headers).get("Idempotency-Key")).toBeTruthy();
      expect((options?.body as FormData).get("file")).toBe(raw);
      expect((options?.body as FormData).get("exclude_file_id")).toBe(page.id);
      return new Response('{"id":"31"}');
    }
    if (path === "/api/files/21/versions") {
      expect(JSON.parse(options?.body as string)).toEqual({ asset_id: "31", expected_version: 3 });
      return new Response('{"id":"41"}');
    }
    if (path === "/api/file-versions/41/sources") {
      sources++;
      expect(JSON.parse(options?.body as string)).toEqual({
        content: sources === 1 ? "one\n" : "two\n", order_key: sources - 1, requirement: "required",
      });
      return sources === 1 ? new Response('{"id":"51"}') : new Response(JSON.stringify({ error: { code, message: "原文导入失败：内部数据库异常" } }), { status: 500 });
    }
    throw new Error(`Unexpected request: ${String(path)}`);
  });
  await expect(uploadVersion("11", page, raw, true)).rejects.toMatchObject({ message: "原稿已保存，已导入 1 / 3 行。原文导入失败：服务出现错误，请稍后重试。 请在工作台补齐剩余条目。" });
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
