/** Page-relative source markers use the same four decimal places as saved coordinates. */
export function roundSourceCoordinate(value: number): number {
  if (!Number.isFinite(value) || value < 0 || value > 1)
    throw new Error("标记坐标需在 0 至 1 之间。");
  return Math.round(value * 10000) / 10000;
}
