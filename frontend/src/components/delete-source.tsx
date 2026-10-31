import { useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { removeSourceDrafts } from "../lib/page-drafts";
import { useWorkspace } from "../lib/store";
import type { PageDetail, Source } from "../lib/types";
import { IconButton } from "./ui";

export function DeleteSource({ source, number, disabled = false }: {
  source: Source; number: number; disabled?: boolean;
}) {
  const client = useQueryClient();
  return <IconButton size="icon-sm" className="source-delete" disabled={disabled}
    aria-label={`删除第 ${number} 条`} tooltip="删除条目"
    onClick={() => {
      const state = useWorkspace.getState(), detail = client.getQueryData<PageDetail>(["page", source.page_id]);
      if (!state.user || !detail) return;
      removeSourceDrafts({ userId: state.user.id, teamId: state.activeTeamId,
        projectId: detail.page.project_id, pageId: source.page_id, sourceIds: [source.id] }, [source.id], detail.sources);
    }}><Trash2 size={13}/></IconButton>;
}
