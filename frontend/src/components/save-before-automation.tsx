import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { capturePageSave, savePageSnapshot, type PageSaveSnapshot } from "../lib/page-drafts";
import { pendingPages, useWorkspace } from "../lib/store";
import type { Page, PageDetail, Project, ProjectDetail } from "../lib/types";
import { Button, Dialog, ErrorNotice } from "./ui";
import "./save-before-automation.css";

type Action = CommandContext & {
  projectIds: readonly string[];
  execute: () => void | Promise<void>;
};

/** All automation starts from saved pages; the dialog only reads local draft membership. */
export function useSaveBeforeAutomation(resourceKeys: readonly string[]) {
  const client = useQueryClient(), workspace = useWorkspace();
  const { context, isCurrent } = useCommandContext(["save-before-automation", ...resourceKeys]);
  const [action, setAction] = useState<Action | null>(null);
  const pagesFor = (projectIds: readonly string[]) => {
    const state = useWorkspace.getState();
    return [...new Set(projectIds)].flatMap(projectId =>
      pendingPages(state, state.user?.id || "", state.activeTeamId, projectId));
  };
  const save = useMutation({
    mutationFn: async (sent: { action: Action; pages: PageSaveSnapshot[] }) => {
      for (const page of sent.pages) {
        if (!isCurrent(sent.action)) return;
        await savePageSnapshot(client, page);
      }
      if (isCurrent(sent.action) && pagesFor(sent.action.projectIds).length)
        throw new Error("仍有未保存的页面，请保存后再执行。");
    },
    onSuccess: (_out, sent) => {
      if (!isCurrent(sent.action)) return;
      setAction(null);
      void sent.action.execute();
    },
  });
  useEffect(() => { setAction(null); save.reset(); }, [context.scope, context.identity, save.reset]);
  const run = async (projectIds: readonly string[], execute: Action["execute"]) => {
    if (save.isPending) return;
    if (!pagesFor(projectIds).length) { await execute(); return; }
    save.reset();
    setAction({ ...context, projectIds, execute });
  };
  const pages = action ? pagesFor(action.projectIds) : [];
  const projects = client.getQueryData<Project[]>(["projects", workspace.activeTeamId]) || [];
  const projectName = (id: string) => client.getQueryData<ProjectDetail>(["project", id])?.project.name ||
    projects.find(project => project.id === id)?.name || `项目 ${id}`;
  const pageName = (projectId: string, id: string) => {
    const page = client.getQueryData<PageDetail>(["page", id])?.page ||
      client.getQueryData<Page[]>(["pages", projectId])?.find(page => page.id === id);
    return page?.display_name || page?.name || `页面 ${id}`;
  };
  const dialog = <Dialog open={!!action} onOpenChange={open => { if (!open && !save.isPending) setAction(null); }}
    title="存在未保存的页面"
    description="执行自动化功能前，需保存草稿" showCloseButton={false}>
    <ul className="automation-unsaved-projects" aria-label="未保存草稿的页面">
      {[...new Set(pages.map(page => page.projectId))].map(projectId =>
        <li key={projectId}>
          <h3>{projectName(projectId)}</h3>
          <ul className="automation-unsaved-pages" aria-label={`${projectName(projectId)}的未保存页面`}>
            {pages.filter(page => page.projectId === projectId).map(page =>
              <li key={page.pageId}>{pageName(projectId, page.pageId)}</li>)}
          </ul>
        </li>)}
    </ul>
    <ErrorNotice error={save.error}/>
    <div className="dialog-footer">
      <Button variant="outline" disabled={save.isPending} onClick={() => setAction(null)}>返回</Button>
      <Button variant="primary" busy={save.isPending} onClick={() => {
        if (action && !save.isPending) save.mutate({ action, pages: pages.map(capturePageSave) });
      }}>保存并执行</Button>
    </div>
  </Dialog>;
  return { run, dialog, saving: save.isPending };
}
