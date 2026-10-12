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

export function validateUploadFile(raw: File) {
  if (!raw.size) throw new Error(`${uploadDisplayName(raw.name)} 是空文件。`);
  if (raw.size > 32 * 1024 * 1024) throw new Error(`${uploadDisplayName(raw.name)} 超过 32 MiB 限制。`);
}

async function uploadAsset(projectId: string, kind: string, raw: File, signal?: AbortSignal): Promise<Asset> {
  const body = new FormData();
  body.set("kind", kind);
  body.set("file", raw);
  const asset = await api<Asset>(`/projects/${projectId}/assets`, { method: "POST", key: operationKey(), body, signal });
  signal?.throwIfAborted();
  return asset;
}

/** Replace the current image while keeping that page's source and translation records. */
export async function replaceImage(projectId: string, record: ProjectFile, raw: File, signal?: AbortSignal): Promise<FileVersion> {
  signal?.throwIfAborted();
  if (record.kind !== "image" || !raw.type.startsWith("image/")) throw new Error("请选择图片文件。");
  validateUploadFile(raw);
  const asset = await uploadAsset(projectId, "image", raw, signal);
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
  validateUploadFile(raw);
  const lines =
    record.kind === "text" && importText ? await readTextLines(raw) : [];
  signal?.throwIfAborted();
  const asset = await uploadAsset(projectId, record.kind, raw, signal);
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
      `原稿已保存，已导入 ${added} / ${lines.length} 行。${errorMessage(error)} 请在工作台补齐剩余条目。`,
    );
  }
  signal?.throwIfAborted();
  return version;
}
