export const TERM_TYPES = [
  { value: 1, label: "人物" },
  { value: 2, label: "地点" },
  { value: 3, label: "时间" },
  { value: 4, label: "物品" },
  { value: 5, label: "技能" },
  { value: 6, label: "事件" },
  { value: 999, label: "其他" },
] as const;

export type TermType = typeof TERM_TYPES[number]["value"];
export const TERM_TYPE_OPTIONS = TERM_TYPES.map(({ value, label }) => ({ value: String(value), label }));
/** Browser drafts created before classification have no type; never send an implicit zero. */
export const normalizeTermType = (value: unknown): TermType => TERM_TYPES.find(type => type.value === value)?.value ?? 999;
export const termTypeLabel = (value: unknown): string => TERM_TYPES.find(type => type.value === normalizeTermType(value))!.label;
