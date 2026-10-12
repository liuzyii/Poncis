import { useEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { api } from "../lib/api";
import { parseSourceOrder } from "../lib/source-order";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { Select } from "./select";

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
  const [content, setContent] = useState(""),
    [position, setPosition] = useState("inside"),
    [lineBreak, setLineBreak] = useState(false),
    [orderInput, setOrderInput] = useState(String(source?.order_key ?? order)),
    notice = useNotice(),
    userId = useWorkspace(s => s.user?.id),teamId=useWorkspace(s=>s.activeTeamId);
  const context = useRef({ source, versionId, userId,teamId }),mounted=useRef(true);
  context.current = { source, versionId, userId,teamId };
  useEffect(()=>{mounted.current=true;return()=>{mounted.current=false;};},[]);
  const initializedSource = useRef<Partial<Source> | null | undefined>(undefined);
  useEffect(() => {
    // Collaboration can change the next default order while this form has an unsaved draft.
    if (initializedSource.current === source) return;
    initializedSource.current = source;
    setContent(source?.content || "");
    setPosition(source?.position_type || "inside");
    setLineBreak(source?.line_break_after || false);
    setOrderInput(String(source?.order_key ?? order));
  }, [source, order]);
  const effectiveRequirement = fileKind === "text" && !content.trim() ? "separator" : "required",
    parsedOrder = parseSourceOrder(orderInput),
    orderInvalid = parsedOrder === null;
  const save = useMutation({
    mutationKey: ["add-source", versionId],
    mutationFn: async (sent: { source: Partial<Source> | null; versionId: string; userId: string | undefined;teamId:string }) => {
      // The submit button is disabled too; this keeps a direct form callback from posting a coerced order.
      const orderKey = parseSourceOrder(orderInput);
      if (orderKey === null) throw new Error("条目顺序需为正整数");
      const updated = await api<Source>(`/file-versions/${sent.versionId}/sources`, {
        method: "POST",
        body: {
          content,
          order_key: orderKey,
          requirement: effectiveRequirement,
          ...(fileKind === "image"
            ? {
                position_type: position,
                ...(source?.x !== undefined && source?.x !== null &&
                    source?.y !== undefined && source?.y !== null
                  ? { x: source.x, y: source.y } : {}),
              }
            : { line_break_after: lineBreak }),
        },
      });
      return { updated, sent };
    },
    onSuccess: async ({ updated, sent }) => {
      const isCurrent = () => mounted.current&&context.current.source === sent.source && context.current.versionId === sent.versionId &&
        useWorkspace.getState().user?.id === sent.userId&&useWorkspace.getState().activeTeamId===sent.teamId;
      if (!isCurrent()) return;
      await onSaved(updated);
      if (!isCurrent()) return;
      onClose();
      notice("原文条目已保存。");
    },
  });
  return (
    <Dialog
      open={source !== null}
      onOpenChange={(o) => {
        if (!o&&!save.isPending) onClose();
      }}
      title="添加原文条目"
      description="填好文字和标记位置，译文随后可以直接填写。"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (source===null||orderInvalid || save.isPending||!e.currentTarget.reportValidity()) return;
          save.mutate({ source, versionId, userId,teamId });
        }}
      >
        <Field label="原文">
          <textarea
            autoFocus
            rows={4}
            disabled={save.isPending}
            value={content}
            onChange={(e) => setContent(e.target.value)}
            maxLength={100000}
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
              onChange={(e) => setOrderInput(e.target.value)}
            />
          </Field>
        </div>
        {orderInvalid && (
          <p className="muted">条目顺序需为正整数，保存前请修正。</p>
        )}
        {fileKind === "image" ? (
          <Field label="标记类型">
            <Select aria-label="标记类型" value={position} disabled={save.isPending} onValueChange={setPosition}
              options={[{ value: "inside", label: "框内" }, { value: "outside", label: "框外" }]} />
          </Field>
        ) : (
          <label className="check-label">
            <input
              type="checkbox"
              disabled={save.isPending}
              checked={lineBreak}
              onChange={(e) => setLineBreak(e.target.checked)}
            />
            本条之后换行
          </label>
        )}
        <ErrorNotice error={save.error} />
        <div className="dialog-footer split">
          <span />
          <Button type="submit" busy={save.isPending} disabled={orderInvalid}>
            保存条目
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
