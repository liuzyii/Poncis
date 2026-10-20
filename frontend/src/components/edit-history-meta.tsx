export function EditHistoryMeta({ editorName, recordedAt, current }: {
  editorName: string;
  recordedAt: string | null;
  current: boolean;
}) {
  return <div className="history-meta">
    <span>{editorName}</span>
    {recordedAt && <time dateTime={recordedAt}>{new Date(recordedAt).toLocaleString("zh-CN", {
      year: "numeric", month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
    })}</time>}
    {current && <span className="history-current">当前</span>}
  </div>;
}
