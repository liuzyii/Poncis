const sizeFormat = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });
const sizeUnits = ["KiB", "MiB", "GiB", "TiB"];

/** Use one 1024-based byte scale in artifact lists, task results and project statistics. */
export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  let size = bytes / 1024, unit = 0;
  while (size >= 1024 && unit < sizeUnits.length - 1) { size /= 1024; unit++; }
  return `${sizeFormat.format(size)} ${sizeUnits[unit]}`;
}
