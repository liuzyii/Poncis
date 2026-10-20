import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { draftKey, proofDraftKey, sourceDraftKey, useWorkspace } from "../lib/store";
import type { PageDetail, Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, IconButton, useNotice } from "./ui";

type DeleteInput = CommandContext & { source: Source; real: boolean };

export function DeleteSource({ source, number, onRefresh, onDiscard, disabled = false, sourceLanguage }: {
  source: Source;
  number: number;
  onRefresh: () => void | Promise<unknown>;
  onDiscard?: () => void | Promise<void>;
  disabled?: boolean;
  sourceLanguage?: string;
}) {
  const [captured, setCaptured] = useState<Source | null>(null), notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([source.page_id, source.id]);
  const remove = useMutation({
    mutationKey: ["delete-source", source.page_id],
    mutationFn: async (sent: DeleteInput) => {
      if (onDiscard) await onDiscard();
      else await api<void>(`/sources/${sent.source.id}`, { method: "DELETE" });
      return sent.source;
    },
    onSuccess: async (removed, sent) => {
      const actorId = sent.actorId || "", state = useWorkspace.getState();
      // The receipt still owns the deleted source after the dialog closes or the page changes,
      // but only for the same login session.
      if (!isSameActor(sent)) return;
      // A local draft discard never touched the server; only a real deletion changes recent projects.
      if (sent.real) void client.invalidateQueries({ queryKey: ["recent-projects"] });
      // Clear only drafts belonging to the removed source; surviving drafts keep their stable IDs.
      for (const key of Object.keys(state.drafts)) {
        if (key === sourceDraftKey(removed.id, actorId) || key === draftKey(removed.id, actorId) ||
          key === proofDraftKey(removed.id, actorId) || key.startsWith(`${removed.id}:`))
          state.clearDraft(key);
      }
      if (state.selectedSource === removed.id) state.selectSource(null);
      client.setQueryData<PageDetail>(["page", removed.page_id], detail => detail && ({
        ...detail,
        sources: detail.sources.filter(entry => entry.id !== removed.id),
      }));
      if (!isCurrent(sent)) return;
      setCaptured(null);
      await onRefresh();
      if (!isCurrent(sent)) return;
      notice("条目已删除，后续编号已更新。");
    },
    onError: async (error, sent) => {
      if (!isSameActor(sent) || !isCurrent(sent)) return;
      if (error instanceof ApiError && error.status === 409) await onRefresh();
    },
  });
  const removeError = remove.variables && isSameActor(remove.variables) ? remove.error : null;
  useEffect(() => { setCaptured(null); remove.reset(); }, [context.scope, context.identity, remove.reset]);
  const user = useWorkspace(s => s.user),
    originalDraft = useWorkspace(s => s.drafts[sourceDraftKey(source.id, user?.id || "")]),
    hasDrafts = useWorkspace(s => Object.keys(s.drafts).some(key => key.startsWith(`${source.id}:`) || key.startsWith(`original:${source.id}:`)));
  return <>
    <IconButton size="icon-sm" className="source-delete" disabled={disabled} aria-label={`删除第 ${number} 条`} tooltip="删除条目"
      onClick={() => { remove.reset(); setCaptured({ ...source }); }}><Trash2 size={13}/></IconButton>
    <Dialog open={!!captured} title={`删除第 ${number} 条？`}
      description="此条目的原文、标记和各语言译文将从工作台移除，后续条目重新连续编号。"
      onOpenChange={open => { if (!open && !remove.isPending) setCaptured(null); }}>
      <p className="delete-source-preview reading-content" lang={sourceLanguage}>{captured?.raw || originalDraft?.content || "（空原文）"}</p>
      {hasDrafts && <p className="muted small">本条尚未保存的草稿也会移除。</p>}
      <ErrorNotice error={removeError}/>
      <div className="dialog-footer">
        <Button variant="ghost" disabled={remove.isPending} onClick={() => setCaptured(null)}>取消</Button>
        <Button variant="danger" busy={remove.isPending} disabled={!captured}
          onClick={() => { if (captured && !remove.isPending) remove.mutate({ ...context, source: captured, real: !onDiscard }); }}>确认删除</Button>
      </div>
    </Dialog>
  </>;
}
