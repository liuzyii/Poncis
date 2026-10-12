import { useEffect, useRef, useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Download, LoaderCircle, Plus, Trash2, X } from "lucide-react";
import { api, ApiError, listPage } from "../lib/api";
import { useWorkspace } from "../lib/store";
import type { ExportListItem, ProjectDetail, SignedURL, User } from "../lib/types";
import { BackLink } from "../components/back";
import { ExportDialog } from "../components/tasks";
import { Button, Dialog, Empty, ErrorNotice, IconButton, Loading, SectionTitle, useNotice } from "../components/ui";
import "./exports.css";

const statusNames = { queued: "排队中", running: "生成中", succeeded: "已完成", failed: "失败", cancelled: "已取消" };
const pending = (item: ExportListItem) => item.status === "queued" || item.status === "running";

function size(bytes: number | null) {
  if (bytes === null) return "—";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GB`;
}
function date(value: string) {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? "—" : parsed.toLocaleString("zh-CN", { hour12: false });
}
function failure(code: string) {
  return ({ storage_failed: "读取原稿失败，请重新导出。", build_failed: "文件生成失败，请重新导出。",
    upload_failed: "文件上传失败，请重新导出。", object_conflict: "文件存储冲突，请重新导出。",
    commit_failed: "文件未能保存，请重新导出。", image_unavailable: "原稿暂不可用，请检查页面后重新导出。" } as Record<string, string>)[code]
    || "导出未完成，请重新创建。";
}
function useExportProject(id: string, userId: string, teamId: string) {
  return useQuery({ queryKey: ["export-project", userId, teamId, id],
    queryFn: ({ signal }) => api<ProjectDetail>(`/projects/${encodeURIComponent(id)}`, { signal }),
    enabled: !!id && !!userId });
}

export function ExportsPage() {
  const user = useWorkspace(state => state.user), teamId = useWorkspace(state => state.activeTeamId);
  const { projectId } = useParams({ strict: false }) as { projectId: string };
  if (!user) return <div className="page exports-page"><Loading /></div>;
  return <ProjectExports key={`${user.id}:${teamId}:${projectId}`} user={user} teamId={teamId} projectId={projectId} />;
}

function ProjectExports({ user, teamId, projectId }: { user: User; teamId: string; projectId: string }) {
  const client = useQueryClient(), project = useExportProject(projectId, user.id, teamId);
  const [pagination, setPagination] = useState({ cursors: [null] as (string | null)[], page: 0 }), [creating, setCreating] = useState(false);
  const readable = project.isSuccess && !project.error && project.data.project.team_id === teamId && project.data.permissions.includes("file.read"),
    canCreate = readable && project.data.permissions.includes("file.export");
  const cursor = pagination.cursors[pagination.page];
  const query = useQuery({ queryKey: ["exports", user.id, teamId, projectId, cursor],
    queryFn: ({ signal }) => {
      const params = new URLSearchParams({ limit: "50" });
      if (cursor) params.set("after", cursor);
      return listPage<ExportListItem>(`/projects/${encodeURIComponent(projectId)}/exports?${params}`, signal);
    },
    refetchInterval: query => query.state.data?.items.some(pending) ? 2000 : false,
    enabled: readable,
  });
  const accessError = project.error || (project.isSuccess && !readable ? new ApiError(403, "forbidden", "当前项目没有原稿读取权限。") : null);
  const page = query.error ? undefined : query.data;
  return <div className="page exports-page">
    <BackLink to="/projects/$projectId" params={{ projectId }}>{project.data?.project.name || "返回项目"}</BackLink>
    <SectionTitle title="导出" description={project.isSuccess ? [project.data.project_set?.name, project.data.project.name].filter(Boolean).join(" · ") : undefined} />
    {readable && <div className="list-toolbar exports-toolbar">
      <Button variant="outline" size="md" disabled={!canCreate} onClick={() => setCreating(true)}><Plus size={16} />新建导出</Button>
    </div>}
    <p className="exports-notes">导出保留创建时的快照；每个项目最多保留 5 份成功文件。</p>
    <ErrorNotice error={accessError} retry={() => void project.refetch()} />
    <ErrorNotice error={query.error} retry={() => void query.refetch()} />
    {!accessError && (project.isPending || (readable && query.isPending)) ? <Loading label="正在读取导出记录…" /> : readable && (page?.items.length ? <div className="exports-table" role="table" aria-label="导出记录">
      <div className="exports-head" role="row"><span role="columnheader">文件</span><span role="columnheader">创建人</span><span role="columnheader">格式</span><span role="columnheader">大小</span><span role="columnheader">状态</span><span role="columnheader">操作</span></div>
      {page.items.map(item => <ExportRow key={item.id} item={item} user={user} teamId={teamId} projectId={projectId} canExport={canCreate} />)}
    </div> : !query.error && <Empty title="暂无导出记录" />)}
    {readable && page && (pagination.page > 0 || page.nextCursor) && <nav className="exports-pagination" aria-label="导出分页">
      <Button variant="ghost" size="sm" disabled={pagination.page === 0 || query.isFetching} onClick={() => setPagination({ ...pagination, page: pagination.page - 1 })}><ChevronLeft size={16} />上一页</Button>
      <span>第 {pagination.page + 1} 页</span>
      <Button variant="ghost" size="sm" disabled={!page.nextCursor || query.isFetching} onClick={() => {
        if (page.nextCursor) setPagination({ cursors: [...pagination.cursors.slice(0, pagination.page + 1), page.nextCursor], page: pagination.page + 1 });
      }}>下一页<ChevronRight size={16} /></Button>
    </nav>}
    <ExportDialog projectId={projectId} canCreate={canCreate} open={creating} onOpenChange={setCreating}
      onCreated={() => {
        setPagination({ cursors: [null], page: 0 });
        void client.invalidateQueries({ queryKey: ["exports", user.id, teamId, projectId] });
      }} />
  </div>;
}

function ExportRow({ item, user, teamId, projectId, canExport }: { item: ExportListItem; user: User; teamId: string; projectId: string; canExport: boolean }) {
  const client = useQueryClient(), notice = useNotice(), [confirming, setConfirming] = useState(false);
  const scope = `${user.id}:${teamId}:${projectId}:${item.id}`, currentScope = useRef(scope); currentScope.current = scope;
  const own = user.admin || item.created_by === user.id;
  const canManage = own && canExport,
    canDelete = canManage && item.status === "succeeded" && item.available;
  const isCurrent = (sent: { scope: string; userId: string; teamId: string }) => {
    const workspace = useWorkspace.getState();
    return currentScope.current === sent.scope && workspace.user?.id === sent.userId && workspace.activeTeamId === sent.teamId;
  };
  const changed = (sent: { userId: string; teamId: string }) => {
    if (useWorkspace.getState().user?.id === sent.userId) void client.invalidateQueries({ queryKey: ["exports", sent.userId, sent.teamId, projectId] });
  };
  const cancel = useMutation({
    mutationFn: (sent: { scope: string; userId: string; teamId: string; id: string }) => api(`/exports/${sent.id}/cancel`, { method: "POST" }),
    onSuccess: (_out, sent) => { changed(sent); if (isCurrent(sent)) notice("导出已取消。"); },
  });
  const remove = useMutation({
    mutationFn: (sent: { scope: string; userId: string; teamId: string; id: string }) => api(`/exports/${sent.id}`, { method: "DELETE" }),
    onSuccess: (_out, sent) => { changed(sent); if (isCurrent(sent)) { setConfirming(false); notice("导出文件已删除。"); } },
  });
  const download = useMutation({
    mutationFn: async (sent: { scope: string; userId: string; teamId: string; assetId: string; name: string | null }) => {
      const signed = await api<SignedURL>(`/assets/${sent.assetId}/access?variant=download`);
      if (!isCurrent(sent)) return;
      const link = document.createElement("a"); link.href = signed.url; link.rel = "noopener noreferrer";
      if (sent.name) link.download = sent.name;
      document.body.appendChild(link); try { link.click(); } finally { link.remove(); }
    },
  });
  useEffect(() => {
    currentScope.current = scope;
    return () => { if (currentScope.current === scope) currentScope.current = ""; };
  }, [scope]);
  const identity = { scope, userId: user.id, teamId }, busy = cancel.isPending || remove.isPending,
    rowError = download.error || cancel.error || (!confirming && remove.error);
  return <div className="exports-row" role="row">
    <div className="exports-file" role="cell">
      <span>{item.artifact_name || "—"}</span>
    </div>
    <div className="exports-created" role="cell"><span>{item.created_by_name}</span><time dateTime={item.created_at}>{date(item.created_at)}</time></div>
    <span className="exports-format" role="cell">{item.format === "zip" ? "zip" : "txt"}</span>
    <span className="exports-size" role="cell">{size(item.size_bytes)}</span>
    <div className={`exports-status exports-status-${item.status}`} role="cell">
      <span>{pending(item) && <LoaderCircle size={14} className="spin" />}{statusNames[item.status]}</span>
      {item.status === "succeeded" && !item.available && <small>文件已移除</small>}
      {item.error && <p>{failure(item.error)}</p>}
    </div>
    <div className="exports-actions" role="cell">
      {item.status === "succeeded" && <Button variant="outline" size="sm" busy={download.isPending}
        disabled={!item.available || !item.artifact_asset_id || busy} onClick={() => {
          if (item.available && item.artifact_asset_id) download.mutate({ ...identity, assetId: item.artifact_asset_id, name: item.artifact_name });
        }}><Download size={14} />下载</Button>}
      {canManage && pending(item) && <Button variant="ghost" size="sm" busy={cancel.isPending} disabled={busy}
        onClick={() => cancel.mutate({ ...identity, id: item.id })}><X size={14} />取消导出</Button>}
      {canDelete && <IconButton tooltip="删除导出" disabled={busy} onClick={() => { remove.reset(); setConfirming(true); }}><Trash2 size={16} /></IconButton>}
    </div>
    {rowError && <div className="exports-row-error"><ErrorNotice error={rowError} /></div>}
    <Dialog open={confirming} onOpenChange={value => { if (!remove.isPending) setConfirming(value); }} title="删除导出文件？"
      description="文件删除后无法下载；项目的原稿、译文与校对保留。">
      <p className="exports-confirm-name">{item.artifact_name || "导出文件"}</p>
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer"><Button variant="ghost" type="button" disabled={remove.isPending} onClick={() => setConfirming(false)}>取消</Button>
        <Button variant="danger" type="button" busy={remove.isPending} disabled={!canDelete} onClick={() => {
          if (canDelete && !remove.isPending) remove.mutate({ ...identity, id: item.id });
        }}>确认删除</Button></div>
    </Dialog>
  </div>;
}
