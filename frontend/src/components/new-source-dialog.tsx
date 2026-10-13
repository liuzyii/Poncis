import { useEffect, useRef } from "react";
import { useMutation } from "@tanstack/react-query";
import { api } from "../lib/api";
import { parseSourceOrder } from "../lib/source-order";
import { contentLengthError, validateContentLength } from "../lib/text";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { Select } from "./select";
import { useFormDraft } from "../lib/form-drafts";

export function NewSourceDialog({
  source,
  onClose,
  versionId,
  fileKind,
  order,
  onSaved,
}: {
  source: Partial<Source> | null;
  onClose: () => void;
  versionId: string;
  fileKind: string;
  order: number;
  onSaved: (source: Source) => void | Promise<unknown>;
}) {
  const notice = useNotice(),
    userId = useWorkspace(s => s.user?.id),teamId=useWorkspace(s=>s.activeTeamId);
  const {value:form,setValue:setForm,accept,reset,beginSave}=useFormDraft(`new-source:${userId || ""}:${teamId}:${versionId}`,{
    content:source?.content || "",position:source?.position_type || "inside",orderInput:String(source?.order_key ?? order),x:source?.x ?? null,y:source?.y ?? null,
  });
  const {content,position,orderInput}=form;
  const context = useRef({ source, versionId, userId,teamId }),mounted=useRef(true);
  context.current = { source, versionId, userId,teamId };
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
  const contentError = contentLengthError(content, "原文"),
    parsedOrder = parseSourceOrder(orderInput),
    orderInvalid = parsedOrder === null;
  const save = useMutation({
    mutationKey: ["add-source", versionId],
    mutationFn: async (sent: { source: Partial<Source> | null; versionId: string; userId: string | undefined;teamId:string;form:typeof form;identity:number;acceptReceipt:typeof accept;endSave:()=>void }) => {
      // The submit button is disabled too; this keeps a direct form callback from posting a coerced order.
      const orderKey = parseSourceOrder(sent.form.orderInput);
      if (orderKey === null) throw new Error("条目顺序需为正整数");
      validateContentLength(sent.form.content, "原文");
      const updated = await api<Source>(`/file-versions/${sent.versionId}/sources`, {
        method: "POST",
        body: {
          content:sent.form.content,
          order_key: orderKey,
          requirement: fileKind === "text" && !sent.form.content.trim() ? "separator" : "required",
          ...(fileKind === "image"
            ? {
                position_type: sent.form.position,
                ...(sent.form.x !== null && sent.form.y !== null
                  ? { x: sent.form.x, y: sent.form.y } : {}),
              }
            : {}),
        },
      });
      return { updated, sent };
    },
    onSuccess: async ({ updated, sent }) => {
      const workspace=useWorkspace.getState();
      if(workspace.user?.id!==sent.userId||workspace.identityVersion!==sent.identity)return;
      sent.acceptReceipt({...sent.form,content:""},sent.form);
      const isCurrent = () => mounted.current&&context.current.source === sent.source && context.current.versionId === sent.versionId &&
        useWorkspace.getState().user?.id === sent.userId&&useWorkspace.getState().activeTeamId===sent.teamId;
      if (!isCurrent()) return;
      await onSaved(updated);
      if (!isCurrent()) return;
      onClose();
      notice("原文条目已保存。");
    },
    onSettled: (_out, _error, sent) => sent.endSave(),
  });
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
          save.mutate({ source, versionId, userId,teamId,form:{...form},identity:useWorkspace.getState().identityVersion,acceptReceipt:accept,endSave:beginSave() });
        }}
      >
        <Field label="原文">
          <textarea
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
        <ErrorNotice error={contentError ? new Error(contentError) : save.error} />
        <div className="dialog-footer split">
          <Button type="button" variant="ghost" disabled={save.isPending} onClick={()=>{reset();onClose();}}>取消</Button>
          <Button type="submit" busy={save.isPending} disabled={orderInvalid || !!contentError}>
            保存条目
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
