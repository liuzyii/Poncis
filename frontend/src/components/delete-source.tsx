import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { sourceDraftKey, useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, IconButton, useNotice } from "./ui";

export function DeleteSource({ source, number, onDeleted, onRefresh }: {
  source: Source;
  number: number;
  onDeleted: (source: Source) => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const [captured, setCaptured] = useState<Source | null>(null), notice = useNotice();
  const remove = useMutation({
    mutationFn: (_actorId: string | undefined) => api<Source>(`/sources/${captured!.id}`, {
      method: "PATCH", body: { expected_version: captured!.version, archived: true },
    }),
    onSuccess: async (out, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      // Clear only drafts belonging to the removed source; surviving drafts keep their stable IDs.
      const state = useWorkspace.getState();
      for (const key of Object.keys(state.drafts)) {
        if (key.startsWith(`${out.id}:`) || key.startsWith(`original:${out.id}:`)) state.clearDraft(key);
      }
      if (state.selectedSource === out.id) state.selectSource(null);
      await onDeleted(out);
      setCaptured(null);
      notice("条目已删除，后续编号已更新。");
    },
    onError: async (error, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      if (error instanceof ApiError && error.status === 409) await onRefresh();
    },
  });
  const changed = !!captured && captured.version !== source.version;
  const user = useWorkspace(s => s.user),
    originalDraft = useWorkspace(s => s.drafts[sourceDraftKey(source.id, user?.id || "")]),
    hasDrafts = useWorkspace(s => Object.keys(s.drafts).some(key => key.startsWith(`${source.id}:`) || key.startsWith(`original:${source.id}:`)));
  return <>
    <IconButton size="icon-sm" className="source-delete" aria-label={`删除第 ${number} 条`} tooltip="删除条目"
      onClick={() => { remove.reset(); setCaptured({ ...source }); }}><Trash2 size={13}/></IconButton>
    <Dialog open={!!captured} title={`删除第 ${number} 条？`}
      description="此条目的原文、标记和各语言译文将从工作台移除，后续条目重新连续编号。"
      onOpenChange={open => { if (!open && !remove.isPending) setCaptured(null); }}>
      <p className="delete-source-preview">{captured?.content || originalDraft?.content || "（空原文）"}</p>
      {hasDrafts && <p className="muted small">本条尚未保存的草稿也会移除。</p>}
      {changed && <p role="alert" className="error-notice">条目已被修改，请取消并重新确认。</p>}
      <ErrorNotice error={remove.error}/>
      <div className="dialog-footer">
        <Button variant="ghost" disabled={remove.isPending} onClick={() => setCaptured(null)}>取消</Button>
        <Button variant="danger" busy={remove.isPending} disabled={changed || !captured} onClick={() => remove.mutate(useWorkspace.getState().user?.id)}>确认删除</Button>
      </div>
    </Dialog>
  </>;
}
