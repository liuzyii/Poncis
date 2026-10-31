import { roundSourceCoordinate } from "../lib/source-position";
import { parseSourceOrder } from "../lib/source-order";
import { contentLengthError } from "../lib/text";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, Dialog, ErrorNotice, Field } from "./ui";
import { Select } from "./select";
import { useFormDraft } from "../lib/form-drafts";

export function NewSourceDialog({ source, onClose, pageId, fileKind, sourceLanguage, order, onAdded }: {
  source: Partial<Source> | null;
  onClose: () => void;
  pageId: string;
  fileKind: string;
  sourceLanguage?: string;
  order: number;
  onAdded: (source: Source) => void;
}) {
  const userId = useWorkspace(state => state.user?.id || ""), teamId = useWorkspace(state => state.activeTeamId);
  const { value: form, setValue: setForm, reset } = useFormDraft(`new-source:${userId}:${teamId}:${pageId}`, {
    content: source?.raw || "", position: source?.position_type || "inside", orderInput: String(source?.order ?? order),
    x: source?.x ?? null, y: source?.y ?? null,
  });
  const contentError = contentLengthError(form.content, "原文"), parsedOrder = parseSourceOrder(form.orderInput),
    orderInvalid = parsedOrder === null || parsedOrder > order;
  const close = () => { reset(); onClose(); };
  return <Dialog open={source !== null} onOpenChange={open => { if (!open) close(); }}
    title="添加原文条目">
    <form onSubmit={event => {
      event.preventDefault();
      if (!source || !userId || orderInvalid || contentError || !event.currentTarget.reportValidity()) return;
      const hasPosition = fileKind === "image" && form.x !== null && form.y !== null;
      onAdded({ id: `new:${crypto.randomUUID()}`, page_id: pageId, raw: form.content, order: parsedOrder!,
        x: hasPosition ? roundSourceCoordinate(form.x!) : null,
        y: hasPosition ? roundSourceCoordinate(form.y!) : null,
        position_type: hasPosition ? form.position : null });
      close();
    }}>
      <Field label="原文">
        <textarea className="reading-content" lang={sourceLanguage} autoFocus rows={4} value={form.content}
          onChange={event => setForm({ ...form, content: event.target.value })} aria-invalid={contentError ? "true" : undefined}/>
      </Field>
      <div className="form-row"><Field label="条目顺序">
        <input type="number" step={1} min={1} max={order} aria-label="条目顺序"
          value={form.orderInput} aria-invalid={orderInvalid ? "true" : undefined}
          onChange={event => setForm({ ...form, orderInput: event.target.value })}/>
      </Field></div>
      {orderInvalid && <p className="muted">条目顺序需为 1 到 {order} 之间的整数。</p>}
      {fileKind === "image" && <Field label="标记类型">
        <Select aria-label="标记类型" value={form.position}
          onValueChange={value => setForm({ ...form, position: value === "outside" ? "outside" : "inside" })}
          options={[{ value: "inside", label: "框内" }, { value: "outside", label: "框外" }]}/>
      </Field>}
      <ErrorNotice error={contentError ? new Error(contentError) : null}/>
      <div className="dialog-footer">
        <Button type="button" variant="ghost" onClick={close}>取消</Button>
        <Button variant="primary" type="submit" disabled={orderInvalid || !!contentError}>添加到草稿</Button>
      </div>
    </form>
  </Dialog>;
}
