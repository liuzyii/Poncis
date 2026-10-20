import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { X } from "lucide-react";
import { api } from "../lib/api";
import { draftKey, proofDraftKey, useWorkspace } from "../lib/store";
import type { Comment, PageDetail, Proof, Source, Translation } from "../lib/types";
import { Button, ErrorNotice, useNotice } from "./ui";
import { EditHistoryMeta } from "./edit-history-meta";
import { TranslationHistoryPanel } from "./translation-history";
import { CharacterInput } from "./character-input";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { useFormDraft } from "../lib/form-drafts";

export function SourceNotes({
  source,
  editable,
  translation,
  translationEditable,
  proofEditable,
  targetLanguage,
}: {
  source: Source;
  editable: boolean;
  translation?: Translation;
  translationEditable: boolean;
  proofEditable: boolean;
  targetLanguage?: string;
}) {
  const [translationHistory, setTranslationHistory] = useState(false),
    [proofHistory, setProofHistory] = useState(false),
    client = useQueryClient(),
    notice = useNotice(),
    query = useQuery({
      queryKey: ["comments", source.id],
      queryFn: () => api<Comment[]>(`/sources/${source.id}/comments`),
    }),
    user = useWorkspace((s) => s.user),
    { context, isCurrent, isSameActor } = useCommandContext([source.id, source.page_id]),
    translationDraft = useWorkspace(s => s.drafts[draftKey(source.id, s.user?.id || "")]),
    proofDraft = useWorkspace(s => s.drafts[proofDraftKey(source.id, s.user?.id || "")]);
  const {value:note,setValue:setNote,dirty,accept,reset,beginSave}=useFormDraft(`source-note:${user?.id || ""}:${source.id}`,{content:""});
  const content=note.content;
  const add = useMutation({
    mutationFn: async (sent: CommandContext & { sourceId: string; content: string; acceptReceipt: typeof accept; endSave: () => void }) => {
      await api(`/sources/${sent.sourceId}/comments`, {
        method: "POST",
        body: { content: sent.content },
      });
      return sent;
    },
    onSuccess: sent => {
      // The note belongs to the original source even after switching entries, but never another session.
      if (!isSameActor(sent)) return;
      sent.acceptReceipt({content:""},{content:sent.content});
      void client.invalidateQueries({queryKey:["recent-projects"]});
      void client.invalidateQueries({queryKey:["comments",sent.sourceId]});
    },
    onSettled: (_out, _error, sent) => sent.endSave(),
  });
  const remove = useMutation({
    mutationFn: ({ comment }: CommandContext & { comment: Comment }) =>
      api(`/comments/${comment.id}`, {
        method: "DELETE",
        body: { expected_version: comment.version },
      }),
    onSuccess: (_out, sent) => {
      if (!isSameActor(sent)) return;
      void client.invalidateQueries({queryKey:["recent-projects"]});
      // Refresh the original source's comments; a source switch must not refetch the new source.
      if (isCurrent(sent)) void query.refetch();
      else void client.invalidateQueries({queryKey:["comments",sent.comment.source_id]});
    },
  });
  const proof = source.proof,
    history = useQuery({
      queryKey: ["source-proofs", source.id],
      queryFn: ({ signal }) => api<Proof[]>(`/sources/${source.id}/proofs`, { signal }),
      enabled: proofHistory,
    }),
    restoreProof = useMutation({
      mutationFn: (sent: CommandContext & { recordId: string; sourceId: string; pageId: string }) =>
        api<Proof>(`/sources/${sent.sourceId}/proofs/${sent.recordId}/restore`, {
          method: "POST",
        }),
      onSuccess: (restored, sent) => {
        if (!isSameActor(sent)) return;
        void client.invalidateQueries({queryKey:["recent-projects"]});
        if (!isCurrent(sent)) {
          // A receipt from another source/team may only refresh its own old resource.
          void client.invalidateQueries({ queryKey: ["source-proofs", sent.sourceId] });
          void client.invalidateQueries({ queryKey: ["progress"] });
          return;
        }
        client.setQueryData<PageDetail>(["page", sent.pageId], current => current && ({
          ...current,
          sources: current.sources.map(value => value.id === sent.sourceId ? { ...value, proof: restored } : value),
        }));
        void client.invalidateQueries({ queryKey: ["source-proofs", sent.sourceId] });
        void client.invalidateQueries({ queryKey: ["progress"] });
        notice("校对正文已恢复，并保留了这次修改记录。");
      },
    });
  const proofRestoring = restoreProof.isPending && restoreProof.variables?.scope === context.scope && restoreProof.variables.identity === context.identity;
  useEffect(() => { add.reset(); remove.reset(); }, [context.scope, context.identity, add.reset, remove.reset]);
  useEffect(() => {
    if (!restoreProof.isPending) restoreProof.reset();
  }, [context.scope, context.identity, restoreProof.isPending, restoreProof.reset]);
  return (
    <div className="notes-panel inline-editor-panel">
      <span className="inline-panel-label">备注</span>
      {query.data
        ?.map((c) => (
          <div className="comment" key={c.id}>
            <p>{c.content}</p>
            <small>{formatTime(c.created_at)}</small>
            {editable && (user?.admin || c.user_id === user?.id) && (
              <button
                aria-label="删除这条备注"
                onClick={() => remove.mutate({ ...context, comment: c })}
              >
                <X size={13} />
              </button>
            )}
          </div>
        ))}
      {editable && (
        <form
          className="comment-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (content.trim() && !add.isPending && e.currentTarget.reportValidity()) add.mutate({ ...context, sourceId: source.id, content, acceptReceipt:accept, endSave:beginSave() });
          }}
        >
          <CharacterInput
            className="reading-content"
            aria-label="添加条目备注"
            maxCharacters={10000}
            characterLabel="备注"
            value={content}
            onChange={(e) => setNote({content:e.target.value})}
            placeholder="添加备注…"
            required
          />
          <Button
            type="submit"
            size="sm"
            variant="outline"
            busy={add.isPending}
            disabled={!content.trim()}
          >
            添加
          </Button>
          {dirty && <Button type="button" size="sm" variant="ghost" disabled={add.isPending} onClick={()=>{reset();add.reset();}}>取消</Button>}
        </form>
      )}
      <ErrorNotice error={query.error || add.error || remove.error} />
      {translation && (
        <details className="source-history" onToggle={e => setTranslationHistory(e.currentTarget.open)}>
          <summary>译文修改记录</summary>
          {translationHistory && (
            <TranslationHistoryPanel
              language={targetLanguage}
              record={translation}
              writable={translationEditable && !translationDraft}
              onRestored={tr => {
                client.setQueryData<PageDetail>(["page", source.page_id], current => current && ({
                  ...current,
                  sources: current.sources.map(value => value.id === source.id ? { ...value, translation: tr } : value),
                }));
                void client.invalidateQueries({ queryKey: ["source-translations", source.id] });
                void client.invalidateQueries({ queryKey: ["progress"] });
              }}
            />
          )}
        </details>
      )}
      <details className="source-history" onToggle={event => setProofHistory(event.currentTarget.open)}>
        <summary>校对正文修改记录</summary>
        {!proof ? <p className="muted small">暂无校对正文修改记录。</p> : proofHistory && (
          <div className="history-panel" role="list" aria-label="校对正文修改记录">
            <ErrorNotice error={history.error || (restoreProof.variables?.scope === context.scope && restoreProof.variables.identity === context.identity ? restoreProof.error : null)} />
            {history.data?.map((row) => (
              <div className="history-row" role="listitem" key={row.id}>
                <div>
                  <EditHistoryMeta editorName={row.creator_name} recordedAt={row.created_at}
                    current={row.id === proof?.id} />
                  <p lang={targetLanguage}>{row.content || "（空白校对正文）"}</p>
                </div>
                {row.id !== proof?.id && <Button
                  size="sm"
                  variant="ghost"
                  disabled={!proofEditable || !!proofDraft || proofRestoring}
                  onClick={() => {
                    if (proofEditable && !proofDraft && !proofRestoring)
                      restoreProof.mutate({ ...context, pageId: source.page_id, recordId: row.id, sourceId: source.id });
                  }}
                  title={proofDraft ? "请先保存或撤销当前校对草稿" : "恢复这一版"}
                >
                  恢复
                </Button>}
              </div>
            ))}
          </div>
        )}
      </details>
    </div>
  );
}
function formatTime(value: string) {
  return new Date(value).toLocaleString("zh-CN", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
