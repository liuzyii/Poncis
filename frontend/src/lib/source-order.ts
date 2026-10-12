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
