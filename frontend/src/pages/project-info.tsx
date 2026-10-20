import { useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../lib/api";
import { useCollaboration, useProject } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import type { Project, ProjectDetail, ProjectStatistics } from "../lib/types";
import { language } from "../lib/language";
import { formatBytes } from "../lib/file-size";
import { Select } from "../components/select";
import { BackLink } from "../components/back";
import { Button, ErrorNotice, Field, Loading, SectionTitle, Tooltip, useNotice } from "../components/ui";
import "./projects.css";
import { CharacterInput, CharacterTextarea } from "../components/character-input";
import { useFormDraft } from "../lib/form-drafts";
import { useCommandContext, type CommandContext } from "../lib/command-context";

function projectForm(project: Project) {
  return { name: project.name, description: project.description, status: project.status,
    version: project.version };
}
const countFormat = new Intl.NumberFormat("zh-CN");

function ProjectStatisticsSection({ projectId }: { projectId: string }) {
  const statistics = useQuery({
    queryKey: ["project-statistics", projectId],
    queryFn: ({ signal }) => api<ProjectStatistics>(`/projects/${projectId}/statistics`, { signal }),
  });
  const value = statistics.data;
  return <section className="project-info-section project-info-statistics-section" aria-labelledby="project-statistics-heading">
    <h2 className="project-info-heading" id="project-statistics-heading">项目统计</h2>
    {statistics.isPending ? <div role="status"><Loading label="正在读取项目统计…"/></div>
      : statistics.error ? <ErrorNotice error={statistics.error} retry={() => void statistics.refetch()}/>
      : value && <>
        <dl className="project-info-statistics">
          <div><dt>页面</dt><dd>{countFormat.format(value.page_count)}</dd></div>
          <div><dt>原文条目</dt><dd>{countFormat.format(value.source_count)}</dd></div>
          <div><dt>已翻译</dt><dd>{countFormat.format(value.translated_count)}</dd></div>
          <div><dt>已校对</dt><dd>{countFormat.format(value.proofread_count)}</dd></div>
          <div><dt><Tooltip text="按非空白字符统计"><span tabIndex={0}>原文字符</span></Tooltip></dt><dd>{countFormat.format(value.source_characters)}</dd></div>
          <div><dt><Tooltip text="按非空白字符统计"><span tabIndex={0}>译文字符</span></Tooltip></dt><dd>{countFormat.format(value.translation_characters)}</dd></div>
          <div className="project-info-storage"><dt><Tooltip text={value.unmeasured_assets > 0 ? `${countFormat.format(value.unmeasured_assets)} 个文件大小未记录` : "上传文件及其历史版本的已记录大小"}><span tabIndex={0}>存储大小</span></Tooltip></dt>
            <dd>{value.storage_bytes === 0 && value.unmeasured_assets > 0 ? "—" : formatBytes(value.storage_bytes)}</dd>
          </div>
        </dl>
      </>}
  </section>;
}

export function ProjectInfoPage() {
  const { projectId } = useParams({ strict: false }) as { projectId: string };
  const query = useProject(projectId);
  useCollaboration(projectId);
  if (query.isPending) return <div className="page project-info-page"><Loading/></div>;
  if (!query.data || (query.error instanceof ApiError && [401, 403, 404].includes(query.error.status))) return <div className="page project-info-page">
    <ErrorNotice error={query.error} retry={() => void query.refetch()}/>
  </div>;
  return <ProjectInfo key={projectId} detail={query.data} readError={query.error} onReload={async () => {
    const result = await query.refetch();
    if (result.isError) throw result.error;
    return result.data!;
  }}/>;
}

function ProjectInfo({ detail, readError, onReload }: { detail: ProjectDetail; readError: unknown; onReload: () => Promise<ProjectDetail> }) {
  const { project, project_set: work, permissions } = detail;
  const client = useQueryClient(), notice = useNotice();
  const { context, isCurrent } = useCommandContext(["project-metadata", project.id]);
  const { value: form, setValue: setForm, dirty, accept, reset, beginSave } = useFormDraft(context.scope, projectForm(project));
  const [conflict, setConflict] = useState(false);
  const canManage = permissions.includes("project.manage");
  const stale = conflict || project.version > form.version;
  const save = useMutation({
    mutationFn: (sent: CommandContext & { projectId: string; form: ReturnType<typeof projectForm>; identity: number; acceptReceipt: typeof accept; endSave: () => void }) => api<Project>(`/projects/${sent.projectId}`, { method: "PATCH", body: {
      name: sent.form.name, description: sent.form.description, status: sent.form.status,
      expected_version: sent.form.version,
    }}),
    onSuccess: (updated, sent) => {
      const workspace=useWorkspace.getState();
      if (workspace.user?.id!==sent.actorId || workspace.identityVersion!==sent.identity) return;
      sent.acceptReceipt(projectForm(updated), sent.form);
      client.setQueryData<ProjectDetail>(["project", sent.projectId], current => current ? { ...current, project: updated } : current);
      void client.invalidateQueries({ queryKey: ["projects"] });
      void client.invalidateQueries({ queryKey: ["recent-projects"] });
      if(isCurrent(sent)){setConflict(false);notice("项目信息已保存。");}
    },
    onError: (error, sent) => {
      if (!isCurrent(sent)) return;
      if (error instanceof ApiError && error.status === 409) {
        setConflict(true);
        void client.invalidateQueries({ queryKey: ["project", sent.projectId] });
      }
    },
    onSettled: (_updated, _error, sent) => sent.endSave(),
  });
  const reload = useMutation({ mutationFn: (_sent: CommandContext) => onReload(), onSuccess: (latest, sent) => {
    if (!isCurrent(sent)) return;
    reset(projectForm(latest.project));
    setConflict(false);
    save.reset();
  }});
  const pending = save.isPending || reload.isPending;
  const writable = canManage && !pending && !stale && !readError && !!form.name.trim() && dirty;
  const workId = work?.id || project.project_set_id;
  return <div className="page project-info-page">
    <BackLink to="/projects/$projectId" params={{ projectId: project.id }}>返回项目</BackLink>
    <SectionTitle title="概况" description={project.name}/>
    <div className="project-info-layout">
      <div className="project-info-main">
        <section className="project-info-section" aria-labelledby="project-metadata-heading">
          <h2 className="project-info-heading" id="project-metadata-heading">基本信息</h2>
          {canManage ? <form onSubmit={event => { event.preventDefault(); if (writable && event.currentTarget.reportValidity()) save.mutate({ ...context, projectId: project.id, form: { ...form }, identity:useWorkspace.getState().identityVersion, acceptReceipt: accept, endSave: beginSave() }); }}>
            <fieldset disabled={!canManage || pending}>
              <Field label="项目名称"><CharacterInput required maxCharacters={200} characterLabel="项目名称" value={form.name}
                onChange={event => setForm({ ...form, name: event.target.value })}/></Field>
              <Field label="项目说明"><CharacterTextarea rows={4} maxCharacters={10000} characterLabel="项目说明" value={form.description}
                onChange={event => setForm({ ...form, description: event.target.value })}/></Field>
              <div className="form-row">
                <Field label="项目状态"><Select value={form.status} disabled={!canManage || pending} onValueChange={status => setForm({ ...form, status })}
                  options={[{ value: "active", label: "进行中" }, { value: "completed", label: "已完成" }, { value: "archived", label: "已归档" }]}/></Field>
              </div>
            </fieldset>
            {(stale || !!readError) && <div className="conflict-notice" role="alert">
              <strong>{readError ? "无法载入最新信息" : "项目信息已被其他人修改"}</strong><p>载入最新信息会替换当前草稿。</p>
              <Button type="button" size="sm" variant="outline" busy={reload.isPending} disabled={save.isPending}
                onClick={() => reload.mutate(context)}>载入最新信息</Button>
            </div>}
            <ErrorNotice error={reload.error || save.error || readError}/>
            {canManage && <div className="project-info-footer">
              {dirty && <Button type="button" variant="ghost" disabled={pending} onClick={()=>{reset();setConflict(false);save.reset();}}>撤销修改</Button>}
              <Button variant="primary" type="submit" size="md" busy={save.isPending} disabled={!writable}>保存信息</Button>
            </div>}
          </form> : <dl className="project-readonly-metadata">
            <div><dt>项目名称</dt><dd>{project.name}</dd></div>
            {project.description && <div><dt>项目说明</dt><dd>{project.description}</dd></div>}
            <div><dt>项目状态</dt><dd className="project-metadata-state">{project.status==="archived"?"已归档":project.status==="completed"?"已完成":"进行中"}</dd></div>
          </dl>}
        </section>
        <ProjectStatisticsSection projectId={project.id}/>
      </div>
      <aside className="project-info-aside">
        <section className="project-info-section" aria-labelledby="project-inheritance-heading">
          <h2 className="project-info-heading" id="project-inheritance-heading">所属项目集</h2>
          <dl className="project-info-facts">
            <div><dt>项目集</dt><dd>{workId ? <Link to="/project-sets/$projectSetId" params={{ projectSetId: workId }}>
              {work?.name || "查看项目集"}</Link> : "—"}</dd></div>
            <div><dt>语言</dt><dd>{language(work?.source_language || project.source_language)} → {language(work?.target_language || detail.project_set?.target_language || "")}</dd></div>
          </dl>
        </section>
      </aside>
    </div>
  </div>;
}
