import { api, errorMessage, operationKey } from "./api";
import { readTextLines } from "./text";
import type { Asset, FileVersion, ProjectFile } from "./types";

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

export function uploadKind(raw: File): ProjectFile["kind"] {
  return isImageUpload(raw) || raw.type.startsWith("image/") || unsupportedImageExtension.test(raw.name)
    ? "image"
    : raw.type === "text/plain" || /\.txt$/i.test(raw.name) ? "text" : "attachment";
}

export function validateUploadFile(raw: File, kind = uploadKind(raw)) {
  if (!raw.size) throw new Error(`${uploadDisplayName(raw.name)} 是空文件。`);
  if (kind === "image" && !isImageUpload(raw)) throw new Error("图片仅支持 JPG/JPEG、PNG、GIF、WebP、BMP，请转换格式后上传。");
  if (kind === "image" && raw.size > maxImageBytes) throw new Error(`图片“${raw.name}”超过 16 MB 限制，请缩小图片后重新选择。`);
  if (raw.size > 32 * 1024 * 1024) throw new Error(`${uploadDisplayName(raw.name)} 超过 32 MiB 限制。`);
}

export function validateUploadName(name: string, existing: ProjectFile[], excludeFileId?: string) {
  if (existing.some(file => !file.archived && file.kind !== "folder" && file.id !== excludeFileId && file.name === name))
    throw new Error(`文件“${name}”与项目已有文件的真实文件名重复，包括文件夹中的文件。请更改本地文件名，或在已有页面的文件设置中更换图片；修改显示名称不能解决重名。`);
}

/** Validate the entire selection before the first page or asset is written. */
export function validateUploadBatch(selected: File[], existing: ProjectFile[]) {
  const names = new Set<string>();
  for (const raw of selected) {
    validateUploadFile(raw);
    if (names.has(raw.name)) throw new Error(`本次选择包含多个名为“${raw.name}”的文件，请更改本地文件名后重新选择。`);
    names.add(raw.name);
    validateUploadName(raw.name, existing);
  }
  const current = existing.filter(file => !file.archived && ["image", "text"].includes(file.kind)).length,
    added = selected.filter(raw => ["image", "text"].includes(uploadKind(raw))).length;
  if (current + added > maxProjectPages)
    throw new Error(`项目最多允许 ${maxProjectPages} 个页面，当前有 ${current} 个，本次选择新增 ${added} 个，超过上限。请减少选择或删除已有页面；文件夹不计入页面数，更换已有图片不增加页面。`);
}

async function uploadAsset(projectId: string, kind: string, raw: File, excludeFileId: string, signal?: AbortSignal): Promise<Asset> {
  const body = new FormData();
  body.set("kind", kind);
  body.set("file", raw);
  body.set("exclude_file_id", excludeFileId);
  const asset = await api<Asset>(`/projects/${projectId}/assets`, { method: "POST", key: operationKey(), body, signal });
  signal?.throwIfAborted();
  return asset;
}

/** Replace the current image while keeping that page's source and translation records. */
export async function replaceImage(projectId: string, record: ProjectFile, raw: File, signal?: AbortSignal): Promise<FileVersion> {
  signal?.throwIfAborted();
  if (record.kind !== "image") throw new Error("只能更换图片页面的原稿。");
  validateUploadFile(raw, "image");
  const asset = await uploadAsset(projectId, "image", raw, record.id, signal);
  return api<FileVersion>(`/files/${record.id}/image`, { method: "PUT",
    body: { asset_id: asset.id, expected_version: record.version }, signal });
}

export async function uploadVersion(
  projectId: string,
  record: ProjectFile,
  raw: File,
  importText: boolean,
  signal?: AbortSignal,
): Promise<FileVersion> {
  signal?.throwIfAborted();
  validateUploadFile(raw, record.kind);
  const lines =
    record.kind === "text" && importText ? await readTextLines(raw) : [];
  signal?.throwIfAborted();
  const asset = await uploadAsset(projectId, record.kind, raw, record.id, signal);
  const version = await api<FileVersion>(`/files/${record.id}/versions`, {
    method: "POST",
    body: { asset_id: asset.id, expected_version: record.version },
    signal,
  });
  signal?.throwIfAborted();
  let added = 0;
  try {
    for (const line of lines) {
      signal?.throwIfAborted();
      await api(`/file-versions/${version.id}/sources`, {
        method: "POST",
        body: line,
        signal,
      });
      added++;
    }
  } catch (error) {
    signal?.throwIfAborted();
    throw new Error(
      `原稿已保存，已导入 ${added} / ${lines.length} 行。原文导入失败：${errorMessage(error)} 请在工作台补齐剩余条目。`,
    );
  }
  signal?.throwIfAborted();
  return version;
}
