import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { api, ApiError } from "../lib/api";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { clearPageDrafts, useWorkspace } from "../lib/store";
import type { FileDetail, FileVersion, Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, IconButton, useNotice } from "./ui";

type Confirmation = CommandContext & { projectId: string; fileId: string; versionId: string; identityVersion: number; sourceSetVersion: number; sources: { id: string; expected_version: number }[] };
type Receipt = { removed_ids: string[]; source_set_version: number };

export function ClearPageSources({ projectId, fileId, version, sources, editable, disabled, hasEntries, onRefresh, onCleared }: {
  projectId: string; fileId: string; version: FileVersion; sources: Source[]; editable: boolean; disabled: boolean; hasEntries: boolean;
  onRefresh: () => Promise<unknown>; onCleared?: () => void;
}) {
  const identityVersion = useWorkspace(state => state.identityVersion);
  const { context, isCurrent, isSameActor } = useCommandContext([projectId, fileId, version.id, String(identityVersion)]);
  const client = useQueryClient(), notice = useNotice();
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);
  const revisions = sources.map(source => ({ id: source.id, expected_version: source.version }));
  const stale = !!confirmation && (confirmation.scope !== context.scope || confirmation.sourceSetVersion !== version.source_set_version ||
    confirmation.sources.length !== revisions.length || confirmation.sources.some(previous =>
      !revisions.some(source => source.id === previous.id && source.expected_version === previous.expected_version)));
  const clear = useMutation({
    mutationKey: ["clear-sources", version.id],
    mutationFn: (sent: Confirmation) => {
      if (!editable || disabled || stale || !isCurrent(sent)) throw new Error("本页条目已变化，请重新确认后清空。");
      return api<Receipt>(`/file-versions/${sent.versionId}/clear-sources`, { method: "POST",
        body: { expected_version: sent.sourceSetVersion, sources: sent.sources } });
    },
    onSuccess: async (out, sent) => {
      if (!isSameActor(sent) || useWorkspace.getState().identityVersion !== sent.identityVersion) return;
      clearPageDrafts(sent.actorId || "", sent.teamId, sent.projectId, sent.fileId, sent.versionId, out.removed_ids);
      client.setQueryData<FileDetail>(["file", sent.fileId], current => current && ({ ...current,
        sources: current.sources.filter(source => !out.removed_ids.includes(source.id)),
        versions: current.versions.map(value => value.id === sent.versionId ? { ...value,
          source_set_version: Math.max(value.source_set_version, out.source_set_version) } : value),
      }));
      await Promise.all([["file", sent.fileId], ["files", sent.projectId], ["progress", sent.projectId]].map(queryKey => client.invalidateQueries({ queryKey })));
      if (!isCurrent(sent)) return;
      setConfirmation(null);
      onCleared?.();
      notice("本页条目已清空。");
    },
    onError: async (error, sent) => {
      if (isCurrent(sent) && error instanceof ApiError && error.status === 409) await onRefresh();
    },
  });
  useEffect(() => { setConfirmation(null); clear.reset(); }, [context.scope, clear.reset]);
  return <>
    <IconButton tooltip="清空本页条目" busy={clear.isPending} disabled={!editable || disabled || !hasEntries}
      onClick={() => { clear.reset(); setConfirmation({ ...context, projectId, fileId, versionId: version.id, identityVersion, sourceSetVersion: version.source_set_version, sources: revisions }); }}>
      <Trash2 size={18}/>
    </IconButton>
    <Dialog open={confirmation !== null} onOpenChange={open => { if (!open && !clear.isPending) setConfirmation(null); }}
      title="清空本页条目？" description="本页全部原文、标记及对应译文将从工作台移除，本页未保存条目和自动化草稿也会丢弃。图片与共享术语保留。">
      <p>本页共有 {confirmation?.sources.length || 0} 个已保存条目。</p>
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
