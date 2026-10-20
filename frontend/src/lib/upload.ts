import { api, errorMessage, operationKey } from "./api";
import { readTextLines } from "./text";
import type { Page } from "./types";

/** Show a local selection without its extension before the server creates its display name. */
export function uploadDisplayName(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot > 0 && dot < name.length - 1 ? name.slice(0, dot) : name;
}

export function sortUploadFiles(selected: ArrayLike<File>): File[] {
  return Array.from(selected).sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }));
}

export const maxProjectPages = 256;
export const maxImageBytes = 16 * 1024 * 1024;
const imageExtension = /\.(jpe?g|png|bmp|gif|webp)$/i;
const imageTypes = new Set(["image/jpeg", "image/png", "image/bmp", "image/x-ms-bmp", "image/gif", "image/webp"]);
const unsupportedImageExtension = /\.(tiff?|heic|heif|avif|svg)$/i;
export const imageUploadAccept = ".jpg,.jpeg,.png,.bmp,.gif,.webp";

/** The browser can omit MIME; the backend verifies actual image bytes. */
export function isImageUpload(raw: File): boolean {
  return imageTypes.has(raw.type.toLowerCase()) || imageExtension.test(raw.name);
}

/** A project page is only an image or a plain text manuscript. */
export function uploadKind(raw: File): Page["kind"] {
  if (isImageUpload(raw) || raw.type.startsWith("image/") || unsupportedImageExtension.test(raw.name)) return "image";
  if (raw.type === "text/plain" || /\.txt$/i.test(raw.name)) return "text";
  throw new Error(`“${raw.name}”不是支持的图片或文本文件。仅支持 JPG/JPEG、PNG、GIF、WebP、BMP 与 TXT。`);
}

export function validateUploadFile(raw: File, kind = uploadKind(raw)) {
  if (!raw.size) throw new Error(`${uploadDisplayName(raw.name)} 是空文件。`);
  if (kind === "image" && !isImageUpload(raw)) throw new Error("图片仅支持 JPG/JPEG、PNG、GIF、WebP、BMP，请转换格式后上传。");
  if (kind === "image" && raw.size > maxImageBytes) throw new Error(`图片“${raw.name}”超过 16 MB 限制，请缩小图片后重新选择。`);
  if (kind === "text" && !(raw.type === "text/plain" || /\.txt$/i.test(raw.name)))
    throw new Error(`“${raw.name}”不是 TXT 文本文件。`);
  if (raw.size > 32 * 1024 * 1024) throw new Error(`${uploadDisplayName(raw.name)} 超过 32 MiB 限制。`);
}

export function validateUploadName(name: string, existing: Page[], excludePageId?: string) {
  if (existing.some(page => page.id !== excludePageId && page.name === name))
    throw new Error(`文件“${name}”与项目已有页面的真实文件名重复。请更改本地文件名，或在已有页面的页面设置中更换原稿；修改显示名称不能解决重名。`);
}

/** Validate the entire selection before the first page or asset is written. */
export function validateUploadBatch(selected: File[], existing: Page[]) {
  const names = new Set<string>();
  for (const raw of selected) {
    validateUploadFile(raw);
    if (names.has(raw.name)) throw new Error(`本次选择包含多个名为“${raw.name}”的文件，请更改本地文件名后重新选择。`);
    names.add(raw.name);
    validateUploadName(raw.name, existing);
  }
  if (existing.length + selected.length > maxProjectPages)
    throw new Error(`项目最多允许 ${maxProjectPages} 个页面，当前有 ${existing.length} 个，本次选择新增 ${selected.length} 个，超过上限。请减少选择或删除已有页面；更换已有原稿不增加页面。`);
}

async function uploadAsset(projectId: string, kind: Page["kind"], raw: File, excludePageId: string, signal?: AbortSignal): Promise<{ id: string }> {
  const body = new FormData();
  body.set("kind", kind);
  body.set("file", raw);
  body.set("exclude_page_id", excludePageId);
  const asset = await api<{ id: string }>(`/projects/${projectId}/assets`, { method: "POST", key: operationKey(), body, signal });
  signal?.throwIfAborted();
  return asset;
}

/** Bind one uploaded asset to the page without changing its entries, translations or proof. */
function bindPageAsset(pageId: string, assetId: string, signal?: AbortSignal) {
  return api<Page>(`/pages/${pageId}/asset`, {
    method: "PUT",
    body: { asset_id: assetId },
    signal,
  });
}

/** Replace an existing page's raw file; entries, translations and proof keep their identity. */
export async function replacePageAsset(projectId: string, record: Page, raw: File, signal?: AbortSignal): Promise<Page> {
  signal?.throwIfAborted();
  validateUploadFile(raw, record.kind);
  const asset = await uploadAsset(projectId, record.kind, raw, record.id, signal);
  return bindPageAsset(record.id, asset.id, signal);
}

/**
 * Fill one newly created page: upload the original file, bind it to page.asset_id,
 * then import a text page's lines as ordinary entries. Replacing the raw file keeps
 * the page's entries, translations and proof.
 */
export async function uploadPage(
  projectId: string,
  record: Page,
  raw: File,
  importText: boolean,
  signal?: AbortSignal,
): Promise<Page> {
  signal?.throwIfAborted();
  validateUploadFile(raw, record.kind);
  const asset = await uploadAsset(projectId, record.kind, raw, record.id, signal);
  const page = await bindPageAsset(record.id, asset.id, signal);
  if (record.kind === "image") return page;
  const lines = importText ? await readTextLines(raw) : [];
  signal?.throwIfAborted();
  let added = 0;
  try {
    for (const line of lines) {
      signal?.throwIfAborted();
      await api(`/pages/${record.id}/sources`, {
        method: "POST",
        body: {
          raw: line.content,
          order: line.order,
        },
        signal,
      });
      added++;
    }
  } catch (error) {
    signal?.throwIfAborted();
    throw new Error(
      `文本页原稿已保存，已导入 ${added} / ${lines.length} 行。原文导入失败：${errorMessage(error)} 请在工作台补齐剩余条目。`,
    );
  }
  signal?.throwIfAborted();
  return page;
}
