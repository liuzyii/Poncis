import type { Page } from "./types";

// Match the backend's stable ordering without rounding bigint identifiers.
export function comparePageOrder(a: Pick<Page, "id" | "order_key">, b: Pick<Page, "id" | "order_key">) {
  if (a.order_key !== b.order_key) return a.order_key - b.order_key;
  const first = BigInt(a.id), second = BigInt(b.id);
  return first < second ? -1 : first > second ? 1 : 0;
}

// Pages are a flat list: no folders, no archived ancestors, no version nodes.
export function visiblePages(files: readonly Page[]) {
  return [...files].sort(comparePageOrder);
}
