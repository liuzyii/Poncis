import { useEffect } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import type { Translation } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";

/** Saved translation records are append-only; the newest record is the current shared text. */
export function TranslationHistoryPanel({
  record,
  writable,
  onRestored,
  language,
}: {
  record: Translation;
  writable: boolean;
  onRestored: (tr: Translation) => void;
  language?: string;
}) {
  const client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([record.id, record.source_id]);
  const query = useQuery({
      queryKey: ["source-translations", record.source_id],
      queryFn: ({ signal }) =>
        api<Translation[]>(`/sources/${record.source_id}/translations`, { signal }),
    }),
    notice = useNotice();
  const restore = useMutation({
    mutationFn: (sent: CommandContext & { sourceId: string; recordId: string }) =>
      api<Translation>(
        `/sources/${sent.sourceId}/translations/${sent.recordId}/restore`,
        { method: "POST" },
      ),
    onSuccess: (tr, sent) => {
      if (!isSameActor(sent)) return;
      // Restoring a saved translation is a real project edit; refresh the recent list for this session.
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      if (!isCurrent(sent)) {
        void client.invalidateQueries({ queryKey: ["source-translations", sent.sourceId] });
        void client.invalidateQueries({ queryKey: ["progress"] });
        return;
      }
      onRestored(tr);
      void client.invalidateQueries({ queryKey: ["source-translations", sent.sourceId] });
      notice("历史内容已恢复，并保留了这次修改记录。");
    },
  });
  useEffect(() => {
    if (!restore.isPending) restore.reset();
  }, [context.scope, restore.isPending, restore.reset]);
  const restoring = restore.isPending && restore.variables?.scope === context.scope && restore.variables.identity === context.identity;
  return (
    <div className="history-panel" role="list" aria-label="译文修改记录">
      <ErrorNotice error={query.error || (restore.variables?.scope === context.scope && restore.variables.identity === context.identity ? restore.error : null)} />
      {query.data?.map((row) => (
          <div className="history-row" role="listitem" key={row.id}>
            <div>
              <EditHistoryMeta editorName={row.creator_name} recordedAt={row.created_at} current={row.id === record.id}/>
              <p lang={language}>{row.content || "（空白译文）"}</p>
            </div>
            {row.id !== record.id && <Button
              size="sm"
              variant="ghost"
              disabled={!writable || restoring}
              onClick={() => { if (writable && !restoring && isCurrent(context)) restore.mutate({ ...context, sourceId: record.source_id, recordId: row.id }); }}
              title={!writable ? "当前不可恢复" : "恢复这一版"}
            >
              恢复
            </Button>}
          </div>
        ))}
    </div>
  );
}
