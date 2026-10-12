import type { Source } from "./types";

/** Parse a manually edited, positive decimal source order within JS safe integers.
 * An untouched legacy order_key is not subject to this input contract.
 * Invalid/empty values return null and must never be serialized as an order key.
 */
export function parseSourceOrder(input: string): number | null {
  // Only a plain decimal string is a manual order: "1e2", "2.5" and "-1" are rejected rather than coerced.
  const trimmed = input.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value) || value < 1) return null;
  return value;
}

/** Identify revisions caused solely by this insertion/move, for rebasing other page drafts.
 * Additional edits remain conflicts; a page refresh must never silently accept their revision.
 */
export function shiftedSourceVersions(before: Source[], after: Source[], changed: Source): Map<string, number> {
  const revisions = new Map<string, number>();
  if (changed.archived) return revisions;
  const others = before.filter(source => !source.archived && source.id !== changed.id &&
    source.file_version_id === changed.file_version_id)
    .sort((a, b) => a.order_key - b.order_key || a.id.localeCompare(b.id, "en", { numeric: true }));
  const current = new Map(after.map(source => [source.id, source]));
  for (const [index, old] of others.entries()) {
    const position = index + 1 + Number(index + 1 >= changed.order_key),
      fresh = current.get(old.id);
    if (!fresh || old.order_key === position || fresh.order_key !== position || fresh.version !== old.version + 1)
      continue;
    if (fresh.file_version_id === old.file_version_id && fresh.content === old.content &&
      fresh.x === old.x && fresh.y === old.y && fresh.position_type === old.position_type &&
      fresh.line_break_after === old.line_break_after && fresh.requirement === old.requirement &&
      fresh.archived === old.archived && fresh.text_version === old.text_version)
      revisions.set(old.id, fresh.version);
  }
  return revisions;
}
