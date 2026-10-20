import { useEffect, useRef } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import { roundSourceCoordinate } from "../lib/source-position";
import { parseSourceOrder } from "../lib/source-order";
import { contentLengthError, validateContentLength } from "../lib/text";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import type { Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { Select } from "./select";
import { useFormDraft } from "../lib/form-drafts";

export function NewSourceDialog({
  source,
  onClose,
  pageId,
  fileKind,
  sourceLanguage,
  order,
  onSaved,
}: {
  source: Partial<Source> | null;
  onClose: () => void;
  pageId: string;
  fileKind: string;
  sourceLanguage?: string;
  order: number;
  onSaved: (source: Source) => void | Promise<unknown>;
}) {
  const notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([pageId, source?.id]);
  const {value:form,setValue:setForm,accept,reset,beginSave}=useFormDraft(`new-source:${context.actorId || ""}:${context.teamId}:${pageId}`,{
    content:source?.raw || "",position:source?.position_type || "inside",orderInput:String(source?.order ?? order),x:source?.x ?? null,y:source?.y ?? null,
  });
  const {content,position,orderInput}=form;
  const current=useRef({source,pageId});current.current={source,pageId};
  const isCurrentDialog=(sent:CommandContext&{source:Partial<Source>|null;pageId:string})=>
    isCurrent(sent)&&current.current.source===sent.source&&current.current.pageId===sent.pageId;
  const contentError = contentLengthError(content, "原文"),
    parsedOrder = parseSourceOrder(orderInput),
    orderInvalid = parsedOrder === null;
  const save = useMutation({
    mutationKey: ["add-source", pageId],
    mutationFn: async (sent: CommandContext & { source: Partial<Source> | null; pageId: string; form: typeof form; acceptReceipt: typeof accept; endSave: () => void }) => {
      // The submit button is disabled too; this keeps a direct form callback from posting a coerced order.
      const orderKey = parseSourceOrder(sent.form.orderInput);
      if (orderKey === null) throw new Error("条目顺序需为正整数");
      validateContentLength(sent.form.content, "原文");
      const updated = await api<Source>(`/pages/${sent.pageId}/sources`, {
        method: "POST",
        body: {
          raw:sent.form.content,
          order: orderKey,
          ...(fileKind === "image"
            ? {
                position_type: sent.form.position,
                ...(sent.form.x !== null && sent.form.y !== null
                  ? { x: roundSourceCoordinate(sent.form.x), y: roundSourceCoordinate(sent.form.y) } : {}),
              }
            : {}),
        },
      });
      return { updated, sent };
    },
    onSuccess: async ({ updated, sent }) => {
      if (!isSameActor(sent)) return;
      // Adding an entry is a real project edit; refresh the recent list for this session.
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      sent.acceptReceipt({...sent.form,content:""},sent.form);
      // The saved page belongs to the original scope; refresh its cache even after closing this dialog.
      await onSaved(updated);
      if (!isCurrentDialog(sent)) return;
      onClose();
      notice("原文条目已保存。");
    },
    onSettled: (_out, _error, sent) => sent.endSave(),
  });
  useEffect(() => { save.reset(); }, [context.scope, context.identity, save.reset]);
  const saveError = save.variables && isCurrent(save.variables) ? save.error : null;
  return (
    <Dialog
      open={source !== null}
      onOpenChange={(o) => {
        if (!o&&!save.isPending) { reset(); onClose(); }
      }}
      title="添加原文条目"
      description="填好文字和标记位置，译文随后可以直接填写。"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (source===null||orderInvalid || contentError || save.isPending||!e.currentTarget.reportValidity()) return;
          save.mutate({ ...context, source, pageId, form:{...form}, acceptReceipt:accept, endSave:beginSave() });
        }}
      >
        <Field label="原文">
          <textarea
            className="reading-content"
            lang={sourceLanguage}
            autoFocus
            rows={4}
            disabled={save.isPending}
            value={content}
            onChange={(e) => setForm({...form,content:e.target.value})}
            aria-invalid={contentError ? "true" : undefined}
          />
        </Field>
        <div className="form-row">
          <Field label="条目顺序">
            <input
              type="number"
              disabled={save.isPending}
              step={1}
              min={1}
              aria-label="条目顺序"
              aria-invalid={orderInvalid ? "true" : undefined}
              value={orderInput}
              onChange={(e) => setForm({...form,orderInput:e.target.value})}
            />
          </Field>
        </div>
        {orderInvalid && (
          <p className="muted">条目顺序需为正整数，保存前请修正。</p>
        )}
        {fileKind === "image" && (
          <Field label="标记类型">
            <Select aria-label="标记类型" value={position} disabled={save.isPending} onValueChange={value=>setForm({...form,position:value === "outside" ? "outside" : "inside"})}
              options={[{ value: "inside", label: "框内" }, { value: "outside", label: "框外" }]} />
          </Field>
        )}
        <ErrorNotice error={contentError ? new Error(contentError) : saveError} />
        <div className="dialog-footer split">
          <Button type="button" variant="ghost" disabled={save.isPending} onClick={()=>{reset();onClose();}}>取消</Button>
          <Button variant="primary" type="submit" busy={save.isPending} disabled={orderInvalid || !!contentError}>
            保存条目
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
