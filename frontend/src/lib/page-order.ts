import type { ProjectFile } from "./types";

// Match the backend's stable ordering without rounding bigint identifiers.
export function comparePageOrder(a: Pick<ProjectFile, "id" | "order_key">, b: Pick<ProjectFile, "id" | "order_key">) {
  if (a.order_key !== b.order_key) return a.order_key - b.order_key;
  const first = BigInt(a.id), second = BigInt(b.id);
  return first < second ? -1 : first > second ? 1 : 0;
}

export function visibleProjectFiles(files: readonly ProjectFile[]) {
  const byId = new Map(files.map(file => [file.id, file]));
  return files.filter(file => {
    const ancestors = new Set<string>();
    let current: ProjectFile | undefined = file;
    while (current) {
      if (current.archived || ancestors.has(current.id)) return false;
      ancestors.add(current.id);
      if (!current.parent_id) return true;
      current = byId.get(current.parent_id);
    }
    return false;
  }).sort(comparePageOrder);
}
