import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { clearPageDrafts } from "../lib/store";
import type { PageDetail, Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, IconButton, useNotice } from "./ui";

type Confirmation = CommandContext & { projectId: string; pageId: string; sourceIds: string[] };
type Receipt = { removed_ids: string[] };

export function ClearPageSources({ projectId, pageId, sources, editable, disabled, hasEntries, onRefresh, onCleared }: {
  projectId: string; pageId: string; sources: Source[]; editable: boolean; disabled: boolean; hasEntries: boolean;
  onRefresh: () => Promise<unknown>; onCleared?: () => void;
}) {
  const { context, isCurrent, isSameActor } = useCommandContext([projectId, pageId]);
  const client = useQueryClient(), notice = useNotice();
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);
  const ids = sources.map(source => source.id);
  const stale = !!confirmation && (confirmation.scope !== context.scope || confirmation.identity !== context.identity ||
    confirmation.sourceIds.length !== ids.length || confirmation.sourceIds.some(id => !ids.includes(id)));
  const clear = useMutation({
    mutationKey: ["clear-sources", pageId],
    mutationFn: (sent: Confirmation) => {
      if (!editable || disabled || stale || !isCurrent(sent)) throw new Error("本页条目已变化，请重新确认后清空。");
      return api<Receipt>(`/pages/${sent.pageId}/clear-sources`, { method: "POST",
        body: { sources: sent.sourceIds.map(id => ({ id })) } });
    },
    onSuccess: async (out, sent) => {
      if (!isSameActor(sent)) return;
      clearPageDrafts(sent.actorId || "", sent.pageId, out.removed_ids);
      client.setQueryData<PageDetail>(["page", sent.pageId], current => current && ({ ...current,
        sources: current.sources.filter(source => !out.removed_ids.includes(source.id)),
      }));
      await Promise.all([["page", sent.pageId], ["pages", sent.projectId], ["progress", sent.projectId],
        ["project-statistics", sent.projectId], ["recent-projects"]].map(queryKey => client.invalidateQueries({ queryKey })));
      if (!isCurrent(sent)) return;
      setConfirmation(null);
      onCleared?.();
      notice("本页条目已清空。");
    },
    onError: async (error, sent) => {
      if (isCurrent(sent) && error instanceof ApiError && error.status === 409) await onRefresh();
    },
  });
  useEffect(() => { setConfirmation(null); clear.reset(); }, [context.scope, context.identity, clear.reset]);
  return <>
    <IconButton tooltip="清空本页条目" busy={clear.isPending} disabled={!editable || disabled || !hasEntries}
      onClick={() => { clear.reset(); setConfirmation({ ...context, projectId, pageId, sourceIds: ids }); }}>
      <Trash2 size={18}/>
    </IconButton>
    <Dialog open={confirmation !== null} onOpenChange={open => { if (!open && !clear.isPending) setConfirmation(null); }}
      title="清空本页条目？" description="本页全部原文、标记及对应译文将从工作台移除，未保存修改也会丢弃。图片与共享术语保留。">
      <p>本页共有 {confirmation?.sourceIds.length || 0} 个已保存条目。</p>
      {stale && <p className="error-notice" role="alert">本页条目已变化，请取消后重新确认。</p>}
      <ErrorNotice error={clear.error}/>
      <div className="dialog-footer">
        <Button type="button" variant="outline" disabled={clear.isPending} onClick={() => setConfirmation(null)}>取消</Button>
        <Button type="button" variant="danger" busy={clear.isPending} disabled={!editable || disabled || stale}
          onClick={() => { if (confirmation && !clear.isPending && !disabled && !stale) clear.mutate(confirmation); }}>确认清空</Button>
      </div>
    </Dialog>
  </>;
}
