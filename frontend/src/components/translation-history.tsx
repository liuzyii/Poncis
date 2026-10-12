import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import type { Translation, TranslationHistory } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";

export function TranslationHistoryPanel({
  record,
  writable,
  onRestored,
}: {
  record: Translation;
  writable: boolean;
  onRestored: (tr: Translation) => void;
}) {
  const client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([record.id, record.source_id, record.target_id]);
  const query = useQuery({
      queryKey: ["translation-history", record.id, record.version],
      queryFn: ({ signal }) =>
        api<TranslationHistory[]>(`/translations/${record.id}/history`, { signal }),
    }),
    notice = useNotice();
  const restore = useMutation({
    mutationFn: (sent: CommandContext & { historyId: string; record: Translation }) =>
      api<Translation>(`/translations/${sent.record.id}/restore`, {
        method: "POST",
        body: { history_id: sent.historyId, expected_version: sent.record.version },
      }),
    onSuccess: (tr, sent) => {
      if (!isSameActor(sent)) return;
      if (!isCurrent(sent)) {
        void client.invalidateQueries({ queryKey: ["translations", sent.record.source_id, sent.record.target_id] });
        void client.invalidateQueries({ queryKey: ["translation-history", sent.record.id] });
        void client.invalidateQueries({ queryKey: ["progress"] });
        return;
      }
      onRestored(tr);
      notice("历史内容已恢复，并保留了这次修改记录。");
    },
  });
  useEffect(() => { restore.reset(); }, [context.scope, restore.reset]);
  const restoring = restore.isPending && restore.variables?.scope === context.scope;
  return (
    <div className="history-panel" role="list" aria-label="译文修改记录">
      <ErrorNotice error={query.error || (restore.variables?.scope === context.scope ? restore.error : null)} />
      {query.data
        ?.slice()
        .reverse()
        .map((h) => (
          <div className="history-row" role="listitem" key={h.id}>
            <div>
              <EditHistoryMeta editorName={h.editor_name} recordedAt={h.recorded_at}
                current={h.translation_version === record.version}/>
              <p>{h.content || "（空白译文）"}</p>
            </div>
            {h.translation_version !== record.version && <Button
              size="sm"
              variant="ghost"
              disabled={!writable || restoring}
              onClick={() => { if (writable && !restoring && isCurrent(context)) restore.mutate({ ...context, historyId: h.id, record }); }}
              title={!writable ? "当前不可恢复" : "恢复这一版"}
            >
              恢复
            </Button>}
          </div>
        ))}
    </div>
  );
}
