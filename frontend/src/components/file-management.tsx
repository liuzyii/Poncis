import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ImagePlus, Save, Trash2, X } from "lucide-react";
import { api, ApiError, errorMessage } from "../lib/api";
import type { Page } from "../lib/types";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { imageUploadAccept, replacePageAsset, uploadDisplayName, validateUploadFile, validateUploadName } from "../lib/upload";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { CharacterInput } from "./character-input";
import { useFormDraft } from "../lib/form-drafts";
import { useWorkspace } from "../lib/store";

const fileMetadata = (file: Page) => ({ displayName: file.display_name });

interface FileCommand extends CommandContext {
  pageId: string;
  projectId: string;
}
interface FileSaveCommand extends FileCommand {
  file: Page;
  displayName: string;
  replacement: File | null;
  form: ReturnType<typeof fileMetadata>;
  acceptReceipt: (saved: ReturnType<typeof fileMetadata>, sent: ReturnType<typeof fileMetadata>) => void;
  endSave: () => void;
}

export function FileManagement({ file, projectFiles, editable = true, renamable = true, onClose, onChanged, onRefresh }: {
  file: Page;
  projectFiles: Page[];
  editable?: boolean;
  renamable?: boolean;
  onClose: () => void;
  onChanged: () => void | Promise<unknown>;
  onRefresh: () => void | Promise<unknown>;
}) {
  const [replacement, setReplacement] = useState<File | null>(null);
  const [preview, setPreview] = useState<string | null>(null);
  const [previewFailed, setPreviewFailed] = useState(false);
  const [selectionError, setSelectionError] = useState<Error | null>(null);
  const uploadController = useRef<AbortController | null>(null), picker = useRef<HTMLInputElement>(null);
  const [confirmation, setConfirmation] = useState(false);
  const notice = useNotice(), client = useQueryClient();
  const { context, isCurrent, isSameActor } = useCommandContext([file.project_id, file.id]);
  const { scope } = context;
  const { value: form, setValue: setForm, dirty: nameDirty, accept, reset, beginSave } = useFormDraft(`file-metadata:${scope}`, fileMetadata(file));
  const displayName = form.displayName;
  const canSave = editable && renamable;
  const ownsReceipt = (sent: FileCommand) => isSameActor(sent);
  const refreshPrevious = (sent: FileCommand) => {
    if (!ownsReceipt(sent)) return;
    for (const queryKey of [["pages", sent.projectId], ["page", sent.pageId], ["progress", sent.projectId], ["project-terms", sent.projectId]]) {
      void client.invalidateQueries({ queryKey });
    }
  };
  const changed = async (sent: FileCommand, deleted = false) => {
    if (!ownsReceipt(sent)) return;
    void client.invalidateQueries({ queryKey: ["recent-projects"] });
    if (!isCurrent(sent)) { refreshPrevious(sent); return; }
    await onChanged();
    if (!isCurrent(sent)) return;
    reset();
    onClose();
    if (deleted) notice(`${label}已删除。`);
  };
  const label = "页面";
  const save = useMutation({
    mutationFn: async (sent: FileSaveCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      if (sent.replacement) {
        validateUploadFile(sent.replacement, sent.file.kind);
        validateUploadName(sent.replacement.name, projectFiles, sent.pageId);
      }
      const controller = new AbortController();
      uploadController.current = controller;
      let stored = sent.file, renamed = false;
      try {
        if (sent.displayName !== stored.display_name) {
          stored = await api<Page>(`/pages/${sent.pageId}`, {
            method: "PATCH", body: { display_name: sent.displayName }, signal: controller.signal,
          });
          renamed = true;
          if (ownsReceipt(sent)) sent.acceptReceipt(fileMetadata(stored), sent.form);
        }
        if (sent.replacement) {
          controller.signal.throwIfAborted();
          if (!isCurrent(sent)) throw new DOMException("操作对象已改变。", "AbortError");
          await replacePageAsset(sent.projectId, stored, sent.replacement, controller.signal);
        }
      } catch (error) {
        if (renamed) {
          if (ownsReceipt(sent)) void client.invalidateQueries({ queryKey: ["recent-projects"] });
          if (isCurrent(sent)) await onRefresh();
          throw new Error(`名称已保存，更换原稿未完成。${errorMessage(error)}`, { cause: error });
        }
        throw error;
      } finally {
        if (uploadController.current === controller) uploadController.current = null;
      }
    },
    onSuccess: (_out, sent) => changed(sent),
    onError: async (error, sent) => {
      if (!isCurrent(sent)) { refreshPrevious(sent); return; }
      if (error instanceof ApiError && error.status === 409) await onRefresh();
    },
    onSettled: (_out,_error,sent)=>sent.endSave(),
  });
  const remove = useMutation({
    mutationFn: (sent: FileCommand) => {
      if (!isCurrent(sent)) throw new Error("操作对象已改变，请重新确认。");
      return api(`/pages/${sent.pageId}`, { method: "DELETE" });
    },
    onSuccess: (_out, sent) => { if(ownsReceipt(sent))useWorkspace.getState().setFormDraft(`file-metadata:${sent.scope}`,null); return changed(sent, true); },
    onError: async (error, sent) => {
      if (error instanceof ApiError && error.status === 409) {
        if (isCurrent(sent)) await onRefresh();
        else refreshPrevious(sent);
      }
    },
  });
  useEffect(() => {
    setReplacement(null);
    setSelectionError(null); setConfirmation(false); save.reset(); remove.reset();
    return () => { uploadController.current?.abort(); };
  }, [scope, save.reset, remove.reset]);
  useEffect(() => {
    if (!canSave) uploadController.current?.abort();
  }, [canSave]);
  useEffect(() => {
    setPreviewFailed(false);
    if (!replacement) { setPreview(null); return; }
    const url = URL.createObjectURL(replacement);
    setPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [replacement]);
  const command = (): FileCommand => ({ ...context, pageId: file.id, projectId: file.project_id, identity:useWorkspace.getState().identityVersion });
  const busy = save.isPending || remove.isPending;
  const nextDisplayName = displayName.trim();
  const dirty = nameDirty || !!replacement;
  const discard = () => { reset(); setReplacement(null); setSelectionError(null); save.reset(); };
  return <Dialog open onOpenChange={open => { if (!open && !busy) { discard(); onClose(); } }}
    title={confirmation ? `删除${label}？` : "页面设置"}
    description={confirmation
      ? "原稿图片、原文、译文、校对、备注和修改记录将一并删除，无法恢复。共享术语表保留。"
      : undefined}>
    {!confirmation ? <form onSubmit={event => {
      event.preventDefault();
      if (canSave && !busy && displayName.trim() && dirty && event.currentTarget.reportValidity())
        save.mutate({ ...command(), file, displayName: nextDisplayName, replacement, form: { ...form }, acceptReceipt:accept, endSave:beginSave() });
    }}>
      <Field label="显示名称"><CharacterInput value={displayName} maxCharacters={255} characterLabel="显示名称" required
        disabled={busy || !canSave} onChange={event => setForm({ ...form, displayName: event.target.value })} /></Field>
      <>
        <div className="field">
          <span>{file.kind === "image" ? "更换图片" : "更换原稿"}</span>
          <input ref={picker} type="file" hidden aria-label={file.kind === "image" ? "更换图片" : "更换原稿"} accept={file.kind === "image" ? imageUploadAccept : ".txt,text/plain"} disabled={busy || !canSave} onChange={event => {
            const selected = event.target.files?.[0];
            event.target.value = "";
            if (!selected) return;
            save.reset();
            try {
              validateUploadFile(selected, file.kind);
              validateUploadName(selected.name, projectFiles, file.id);
              setSelectionError(null); setReplacement(selected);
            } catch (error) {
              setSelectionError(error as Error); setReplacement(null);
            }
          }} />
          <div className="replacement-picker">
            <Button type="button" variant="outline" disabled={busy || !canSave} onClick={() => picker.current?.click()}>
              <ImagePlus size={16}/>{replacement ? "重新选择" : "选择文件"}
            </Button>
            {replacement && <span className="replacement-name">已选择：{uploadDisplayName(replacement.name)}</span>}
          </div>
        </div>
        {replacement && <div className="replacement-preview">
          {file.kind === "image" && preview && !previewFailed && <img src={preview} alt="更换图片预览" onError={() => setPreviewFailed(true)} />}
          {file.kind === "image" && previewFailed && <p className="help-note">当前浏览器无法直接预览所选图片。仍可保存更换，下载文件保持原图。</p>}
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => { setReplacement(null); }}><X size={14}/>取消更换</Button>
        </div>}
        <p className="muted">{file.kind === "image" ? "更换图片不会影响既有的翻译条目" : "更换原稿只更新资产与真实文件名，不会清空或重建既有条目、译文与校对正文。"}</p>
      </>
      <ErrorNotice error={selectionError || save.error} />
      <div className="dialog-footer split">
        <Button type="button" variant="danger" disabled={busy || !editable}
          onClick={() => { remove.reset(); setConfirmation(true); }}>
          <Trash2 size={16} />删除{label}
        </Button>
        <Button variant="primary" type="submit" busy={save.isPending} disabled={!canSave || !dirty}><Save size={16} />保存</Button>
      </div>
    </form> : <>
      <p className="delete-source-preview">{file.display_name}</p>
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer">
        <Button type="button" variant="outline" disabled={busy} onClick={() => setConfirmation(false)}>取消</Button>
        <Button type="button" variant="danger" busy={remove.isPending} disabled={!editable}
          onClick={() => { if (!busy) remove.mutate(command()); }}>确认删除</Button>
      </div>
    </>}
  </Dialog>;
}
