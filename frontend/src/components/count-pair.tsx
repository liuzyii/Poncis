import "./count-pair.css";

export function CountPair({ label, value, total, valueText }: {
  label: string;
  value?: number;
  total?: number;
  valueText?: string;
}) {
  const current = value !== undefined && Number.isFinite(value) ? value : undefined;
  const maximum = total !== undefined && Number.isFinite(total) ? total : undefined;
  const description = valueText ?? `${current ?? "未知"}，共 ${maximum ?? "未知"}`;
  return <span className="count-pair" role="group"
    aria-label={`${label}，${description}`}>
    <span className="count-pair-current" aria-hidden="true">{current ?? "—"}</span>
    <span className="count-pair-total" aria-hidden="true">{maximum ?? "—"}</span>
  </span>;
}
