import { useState } from "react";
import { Trash2 } from "lucide-react";
import { removeSourceDrafts } from "../lib/page-drafts";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";
import { Button, Dialog, IconButton } from "./ui";

export function ClearPageSources({ projectId, pageId, sources, editable, disabled, onCleared }: {
  projectId: string; pageId: string; sources: Source[]; editable: boolean; disabled: boolean;
  onCleared?: () => void;
}) {
  const [open, setOpen] = useState(false);
  return <>
    <IconButton tooltip="清空本页条目" disabled={!editable || disabled || !sources.length} onClick={() => setOpen(true)}>
      <Trash2 size={18}/>
    </IconButton>
    <Dialog open={open} onOpenChange={setOpen} title="清空本页条目？"
      description="条目将从本页草稿中移除。保存本页后生效，保存前可以撤销。">
      <div className="dialog-footer">
        <Button variant="ghost" onClick={() => setOpen(false)}>取消</Button>
        <Button variant="danger" disabled={!editable || disabled} onClick={() => {
          const state = useWorkspace.getState();
          if (!state.user) return;
          removeSourceDrafts({ userId: state.user.id, teamId: state.activeTeamId, projectId, pageId,
            sourceIds: sources.map(source => source.id) }, sources.map(source => source.id), sources);
          setOpen(false);
          onCleared?.();
        }}>确认清空</Button>
      </div>
    </Dialog>
  </>;
}
