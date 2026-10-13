import { CircleAlert } from "lucide-react";

export function DraftIndicator({ name }: { name: string }) {
  const label = `${name} 有未保存修改`;
  return <span className="file-draft-indicator" role="img" aria-label={label} title="有未保存修改">
    <CircleAlert size={16} aria-hidden="true" />
  </span>;
}
