import { afterEach, expect, it, vi } from "vitest";
import type { Page } from "./types";
import {
  maxImageBytes,
  replacePageAsset,
  sortUploadFiles,
  uploadDisplayName,
  uploadKind,
  uploadPage,
  validateUploadBatch,
  validateUploadFile,
  validateUploadName,
} from "./upload";

const page: Page = {
  id: "21",
  project_id: "11",
  name: "page.txt",
  display_name: "page",
  kind: "text",
  order_key: 0,
  asset_id: null,
};
afterEach(() => vi.restoreAllMocks());

it("sorts comic pages naturally without mutating the browser selection", () => {
  const selected = [new File(["x"], "i-10.jpg"), new File(["x"], "i-2.jpg"), new File(["x"], "i-1.jpg")];
  expect(sortUploadFiles(selected).map((file) => file.name)).toEqual(["i-1.jpg", "i-2.jpg", "i-10.jpg"]);
  expect(selected.map((file) => file.name)).toEqual(["i-10.jpg", "i-2.jpg", "i-1.jpg"]);
});

it.each(["empty", "oversized"])("rejects an %s original before any asset or page write", async (kind) => {
  const raw = new File(kind === "empty" ? [] : ["x"], "page.jpg", { type: "image/jpeg" });
  if (kind === "oversized") Object.defineProperty(raw, "size", { value: maxImageBytes + 1 });
  const fetch = vi.spyOn(globalThis, "fetch");
  await expect(uploadPage("11", { ...page, kind: "image" }, raw, false)).rejects.toThrow(
    kind === "empty" ? "空文件" : "16 MB",
  );
  expect(fetch).not.toHaveBeenCalled();
});

it("accepts the 16 MB image boundary and keeps the 32 MiB text limit", () => {
  const image = new File(["image"], "page.jpg", { type: "image/jpeg" });
  Object.defineProperty(image, "size", { value: maxImageBytes });
  expect(() => validateUploadFile(image)).not.toThrow();
  const text = new File(["text"], "page.txt", { type: "text/plain" });
  Object.defineProperty(text, "size", { value: 32 * 1024 * 1024 });
  expect(() => validateUploadFile(text)).not.toThrow();
});

it.each(["jpg", "jpeg", "png", "bmp", "gif", "webp"])("recognizes %s images without browser MIME", (extension) => {
  const raw = new File(["image bytes checked by server"], `page.${extension.toUpperCase()}`);
  expect(uploadKind(raw)).toBe("image");
  expect(() => validateUploadFile(raw, "image")).not.toThrow();
  Object.defineProperty(raw, "size", { value: maxImageBytes + 1 });
  expect(() => validateUploadFile(raw)).toThrow("16 MB");
});

it.each(["tif", "tiff", "heic", "heif", "avif", "svg"])("rejects an unsupported %s image", (extension) => {
  const raw = new File(["unsupported image"], `page.${extension}`);
  expect(uploadKind(raw)).toBe("image");
  expect(() => validateUploadFile(raw)).toThrow("图片仅支持 JPG/JPEG、PNG、GIF、WebP、BMP");
});

it("rejects kinds other than image and plain text", () => {
  expect(uploadKind(new File(["text"], "page.TXT"))).toBe("text");
  expect(() => uploadKind(new File(["pdf"], "page.pdf", { type: "application/pdf" }))).toThrow("不是支持的图片或文本文件");
});

it("checks exact real names in the flat page list while allowing replacement of the same page", () => {
  const existing = [{ ...page, display_name: "用户改名" }];
  expect(() => validateUploadName("page.txt", existing)).toThrow("真实文件名重复");
  expect(() => validateUploadName("page.txt", existing, page.id)).not.toThrow();
  expect(() => validateUploadName("Page.txt", existing)).not.toThrow();
});

it("checks duplicate names inside the selection and the 256 page limit", () => {
  expect(() => validateUploadBatch(
    [new File(["x"], "new.jpg", { type: "image/jpeg" })],
    Array.from({ length: 256 }, (_, index) => ({ ...page, id: String(index), name: `${index}.txt` })),
  )).toThrow("最多允许 256 个页面");
  expect(() => validateUploadBatch(
    [new File(["x"], "same.txt", { type: "text/plain" }), new File(["x"], "same.txt", { type: "text/plain" })],
    [],
  )).toThrow("多个名为");
});

it("replaces an image with the uploaded asset id and no expected version", async () => {
  const raw = new File(["image"], "new.png", { type: "image/png" });
  const requests: { path: string; method?: string; body?: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    requests.push({ path: String(path), method: options?.method, body: options?.body });
    if (String(path) === "/api/projects/11/assets") return new Response(JSON.stringify({ id: "31" }));
    return new Response(JSON.stringify({ ...page, kind: "image", asset_id: "31" }));
  });
  const updated = await replacePageAsset("11", { ...page, kind: "image" }, raw);
  expect(updated.asset_id).toBe("31");
  expect(requests).toEqual([
    { path: "/api/projects/11/assets", method: "POST", body: expect.any(FormData) },
    { path: "/api/pages/21/asset", method: "PUT", body: JSON.stringify({ asset_id: "31" }) },
  ]);
  expect(
    (requests[0].body as FormData).get("exclude_page_id"),
  ).toBe("21");
});

it("imports text lines with their endings after binding the uploaded asset", async () => {
  const raw = new File(["第一行\n第二行\n"], "story.txt", { type: "text/plain" });
  const requests: { path: string; method?: string; body?: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
    requests.push({ path: String(path), method: options?.method, body: options?.body });
    return new Response(JSON.stringify({ id: String(requests.length), asset_id: "31" }));
  });
  await uploadPage("11", page, raw, true);
  expect(requests).toEqual([
    { path: "/api/projects/11/assets", method: "POST", body: expect.any(FormData) },
    { path: "/api/pages/21/asset", method: "PUT", body: JSON.stringify({ asset_id: "1" }) },
    { path: "/api/pages/21/sources", method: "POST", body: JSON.stringify({ raw: "第一行\n", order: 1 }) },
    { path: "/api/pages/21/sources", method: "POST", body: JSON.stringify({ raw: "第二行\n", order: 2 }) },
  ]);
  expect(uploadDisplayName("page.txt")).toBe("page");
});
