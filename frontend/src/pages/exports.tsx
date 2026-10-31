import { useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Download, Info, LoaderCircle, Plus, Trash2, X } from "lucide-react";
import { api, ApiError, errorMessage, listPage } from "../lib/api";
import { useProject } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import { useCommandContext, type CommandContext } from "../lib/command-context";
import { invalidateTaskQueries } from "../lib/task-queries";
import { formatBytes } from "../lib/file-size";
import type { ExportListItem, SignedURL, User } from "../lib/types";
import { BackLink } from "../components/back";
import { ExportDialog } from "../components/tasks";
import { TaskScopeLink } from "../components/task-navigation";
import { Button, Dialog, Empty, ErrorNotice, IconButton, Loading, SectionTitle, Tooltip, useNotice } from "../components/ui";
import "./exports.css";

const statusNames = { queued: "排队中", running: "生成中", succeeded: "已完成", failed: "失败", cancelled: "已取消" };
const pending = (item: ExportListItem) => item.status === "queued" || item.status === "running";

function date(value: string) {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? "—" : parsed.toLocaleString("zh-CN", { hour12: false });
}

export function ExportsPage() {
  const user = useWorkspace(state => state.user), teamId = useWorkspace(state => state.activeTeamId),identityVersion=useWorkspace(state=>state.identityVersion);
  const { projectId } = useParams({ strict: false }) as { projectId: string };
  if (!user) return <div className="page exports-page"><Loading /></div>;
  return <ProjectExports key={`${identityVersion}:${user.id}:${teamId}:${projectId}`} user={user} teamId={teamId} projectId={projectId} />;
}

function ProjectExports({ user, teamId, projectId }: { user: User; teamId: string; projectId: string }) {
  const project = useProject(projectId);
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
    <div className="list-toolbar exports-toolbar">
      {readable && <><Button variant="primary" size="md" disabled={!canCreate} onClick={() => setCreating(true)}><Plus size={16} />新建导出</Button><TaskScopeLink projectId={projectId} kind="export" label="导出任务" compact /></>}
      <Tooltip text="导出保留创建时的快照；每个项目最多保留 5 份成功文件。"><span tabIndex={0} className="exports-policy"><Info size={14} aria-hidden="true"/>保留规则</span></Tooltip>
    </div>
    <ErrorNotice error={accessError} retry={() => void project.refetch()} />
    <ErrorNotice error={query.error} retry={() => void query.refetch()} />
    {!accessError && (project.isPending || (readable && query.isPending)) ? <Loading label="正在读取导出记录…" /> : readable && (page?.items.length ? <div className="exports-table" role="table" aria-label="导出记录">
      <div className="exports-head" role="row"><span role="columnheader">文件</span><span role="columnheader">创建人</span><span role="columnheader">格式</span><span role="columnheader">大小</span><span role="columnheader">状态</span><span role="columnheader">操作</span></div>
      {page.items.map(item => <ExportRow key={item.id} item={item} user={user} projectId={projectId} canExport={canCreate} />)}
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
      }} />
  </div>;
}

function ExportRow({ item, user, projectId, canExport }: { item: ExportListItem; user: User; projectId: string; canExport: boolean }) {
  const client = useQueryClient(), notice = useNotice(), [confirming, setConfirming] = useState(false);
  const identityVersion=useWorkspace(state=>state.identityVersion);
  const {context,isCurrent,isSameActor}=useCommandContext([String(identityVersion),projectId,item.id]);
  const own = user.admin || item.created_by === user.id;
  const canManage = own && canExport,
    canDelete = own && item.status !== "running";
  const changed = (sent: CommandContext) => {
    if (isSameActor(sent)&&useWorkspace.getState().identityVersion===identityVersion) void invalidateTaskQueries(client,sent);
  };
  const failed=(error:unknown,sent:CommandContext)=>{if(isCurrent(sent))notice(errorMessage(error));};
  const cancel = useMutation({
    mutationFn: (sent: CommandContext & {id:string}) => api(`/exports/${sent.id}/cancel`, { method: "POST" }),
    onSuccess: (_out, sent) => { changed(sent); if (isCurrent(sent)) notice("导出已取消。"); },
    onError:failed,
  });
  const retry = useMutation({
    mutationFn:(sent:CommandContext & {id:string})=>api(`/exports/${sent.id}/retry`,{method:"POST"}),
    onSuccess:(_out,sent)=>{changed(sent);if(isCurrent(sent)){notice("已安排重试。");}},
    onError:failed,
  });
  const remove = useMutation({
    mutationFn: (sent: CommandContext & {id:string}) => api(`/exports/${sent.id}`, { method: "DELETE" }),
    onSuccess: (_out, sent) => { changed(sent); if (isCurrent(sent)) { setConfirming(false); notice("任务已删除。"); } },
  });
  const download = useMutation({
    mutationFn: async (sent: CommandContext & {assetId:string;name:string|null}) => {
      const signed = await api<SignedURL>(`/assets/${sent.assetId}/access?variant=download`);
      if (!isCurrent(sent)) return;
      const link = document.createElement("a"); link.href = signed.url; link.rel = "noopener noreferrer";
      if (sent.name) link.download = sent.name;
      document.body.appendChild(link); try { link.click(); } finally { link.remove(); }
    },
    onError:failed,
  });
  const busy = cancel.isPending || remove.isPending || retry.isPending;
  const bytes=item.storage_bytes??item.size_bytes??0;
  return <div className="exports-row" role="row">
    <div className="exports-file" role="cell">
      <span>{item.artifact_name || `${item.project_name} · ${item.format==="zip"?"ZIP":"TXT"}`}</span>
      <small className="exports-mode">{item.mode==="proofread_only"?"已校对译文":"已保存译文"}</small>
      {(item.retry_count??0)>0&&<small className="exports-mode">第 {item.retry_count} 次重试</small>}
    </div>
    <div className="exports-created" role="cell"><span>{item.created_by_name}</span><time dateTime={item.queued_at}>{date(item.queued_at)}</time></div>
    <span className="exports-format" role="cell">{item.format === "zip" ? "zip" : "txt"}</span>
    <span className="exports-size" role="cell">{item.available&&bytes>0?formatBytes(bytes):null}</span>
    <div className={`exports-status exports-status-${item.status}`} role="cell">
      <span>{pending(item) && <LoaderCircle size={14} className="spin" />}{statusNames[item.status]}</span>
      {item.status === "succeeded" && !item.available && <small>文件已移除</small>}
    </div>
    <div className="exports-actions" role="cell">
      {item.status === "succeeded" && <Button variant="outline" size="sm" busy={download.isPending}
        disabled={!item.available || !item.artifact_asset_id || busy} onClick={() => {
          if (item.available && item.artifact_asset_id) download.mutate({ ...context, assetId: item.artifact_asset_id, name: item.artifact_name });
        }}><Download size={14} />下载</Button>}
      {canManage && item.status==="running" && <Button variant="ghost" size="sm" busy={cancel.isPending} disabled={busy}
        onClick={() => cancel.mutate({ ...context, id: item.id })}><X size={14} />取消导出</Button>}
      {canManage&&item.status==="failed"&&<Button variant="outline" size="sm" busy={retry.isPending} disabled={busy}
        onClick={()=>retry.mutate({...context,id:item.id})}>重试</Button>}
      {canDelete && <IconButton tooltip="删除任务" disabled={busy} onClick={() => { remove.reset(); setConfirming(true); }}><Trash2 size={16} /></IconButton>}
    </div>
    <Dialog open={confirming} onOpenChange={value => { if (!remove.isPending) setConfirming(value); }} title="删除任务？"
      description="任务记录及其生成文件将一并删除，无法撤销。项目原稿与已保存的译文不受影响。">
      <p className="exports-confirm-name">{item.artifact_name || "导出文件"}</p>
      <ErrorNotice error={remove.error} />
      <div className="dialog-footer"><Button variant="ghost" type="button" disabled={remove.isPending} onClick={() => setConfirming(false)}>取消</Button>
        <Button variant="danger" type="button" busy={remove.isPending} disabled={!canDelete} onClick={() => {
          if (canDelete && !remove.isPending) remove.mutate({ ...context, id: item.id });
        }}>确认删除</Button></div>
    </Dialog>
  </div>;
}
