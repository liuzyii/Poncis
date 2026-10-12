import { useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError } from "../lib/api";
import { useCollaboration, useProject } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import type { Project, ProjectDetail, ProjectStatistics } from "../lib/types";
import { language } from "../lib/language";
import { Select } from "../components/select";
import { BackLink } from "../components/back";
import { Button, ErrorNotice, Field, Loading, SectionTitle, useNotice } from "../components/ui";

function projectForm(project: Project) {
  return { name: project.name, description: project.description, status: project.status,
    tags: project.tags.join("、"), version: project.version };
}
const tagEncoder = new TextEncoder();
const countFormat = new Intl.NumberFormat("zh-CN");
const sizeFormat = new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 1 });

function storageSize(bytes: number) {
  if (bytes < 1024) return `${countFormat.format(bytes)} B`;
  const units = ["KiB", "MiB", "GiB", "TiB"];
  let size = bytes / 1024, unit = 0;
  while (size >= 1024 && unit < units.length - 1) { size /= 1024; unit++; }
  return `${sizeFormat.format(size)} ${units[unit]}`;
}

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
          <div><dt>已校对</dt><dd>{countFormat.format(value.selected_count)}</dd></div>
          <div><dt>原文字数</dt><dd>{countFormat.format(value.source_characters)}</dd></div>
          <div><dt>译文字数</dt><dd>{countFormat.format(value.translation_characters)}</dd></div>
          <div className="project-info-storage"><dt>存储大小</dt>
            <dd>{value.storage_bytes === 0 && value.unmeasured_assets > 0 ? "—" : storageSize(value.storage_bytes)}</dd>
            {value.unmeasured_assets > 0 && <small>{countFormat.format(value.unmeasured_assets)} 个文件大小未记录</small>}
          </div>
        </dl>
        <p className="project-info-note">字数不含空白；存储按已记录的上传文件大小统计，包含历史版本。</p>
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
  // Keep the version loaded with this draft; collaboration refreshes must not replace local edits.
  const [form, setForm] = useState(() => projectForm(project));
  const [conflict, setConflict] = useState(false);
  const canManage = permissions.includes("project.manage");
  const tags = form.tags.split(/[、,，]/).map(tag => tag.trim()).filter(Boolean);
  const tagError = tags.length > 100 ? "最多 100 个标签。"
    : tags.some(tag => tagEncoder.encode(tag).length > 100) ? "单个标签最多 100 字节。" : "";
  const stale = conflict || project.version > form.version;
  const dirty = form.name !== project.name || form.description !== project.description
    || form.status !== project.status || form.tags !== project.tags.join("、");
  const save = useMutation({
    mutationFn: (_actorId: string | undefined) => api<Project>(`/projects/${project.id}`, { method: "PATCH", body: {
      name: form.name, description: form.description, status: form.status,
      tags, expected_version: form.version,
    }}),
    onSuccess: (updated, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      setForm(projectForm(updated));
      setConflict(false);
      client.setQueryData<ProjectDetail>(["project", project.id], current => current ? { ...current, project: updated } : current);
      void client.invalidateQueries({ queryKey: ["projects"] });
      notice("项目信息已保存。");
    },
    onError: (error, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      if (error instanceof ApiError && error.status === 409) {
        setConflict(true);
        void client.invalidateQueries({ queryKey: ["project", project.id] });
      }
    },
  });
  const reload = useMutation({ mutationFn: (_actorId: string | undefined) => onReload(), onSuccess: (latest, actorId) => {
    if (useWorkspace.getState().user?.id !== actorId) return;
    setForm(projectForm(latest.project));
    setConflict(false);
    save.reset();
  }});
  const pending = save.isPending || reload.isPending;
  const writable = canManage && !pending && !stale && !readError && !!form.name.trim() && !tagError && dirty;
  const workId = work?.id || project.project_set_id;
  return <div className="page project-info-page">
    <BackLink to="/projects/$projectId" params={{ projectId: project.id }}>返回项目</BackLink>
    <SectionTitle title="概况" description={project.name}/>
    <div className="project-info-layout">
      <div className="project-info-main">
        <section className="project-info-section" aria-labelledby="project-metadata-heading">
          <h2 className="project-info-heading" id="project-metadata-heading">基本信息</h2>
          <form onSubmit={event => { event.preventDefault(); if (writable) save.mutate(useWorkspace.getState().user?.id); }}>
            <fieldset disabled={!canManage || pending}>
              <Field label="项目名称"><input required maxLength={200} value={form.name}
                onChange={event => setForm({ ...form, name: event.target.value })}/></Field>
              <Field label="项目说明"><textarea rows={4} maxLength={10000} value={form.description}
                onChange={event => setForm({ ...form, description: event.target.value })}/></Field>
              <div className="form-row">
                <Field label="项目状态"><Select value={form.status} disabled={!canManage || pending} onValueChange={status => setForm({ ...form, status })}
                  options={[{ value: "active", label: "进行中" }, { value: "completed", label: "已完成" }, { value: "archived", label: "已归档" }]}/></Field>
                <Field label="标签" hint="用、或逗号分隔"><input value={form.tags}
                  onChange={event => setForm({ ...form, tags: event.target.value })}/></Field>
              </div>
              {tagError && <p className="muted small" role="alert">{tagError}</p>}
            </fieldset>
            {(stale || !!readError) && <div className="conflict-notice" role="alert">
              <strong>{readError ? "无法载入最新信息" : "项目信息已被其他人修改"}</strong><p>载入最新信息会替换当前草稿。</p>
              <Button type="button" size="sm" variant="outline" busy={reload.isPending} disabled={save.isPending}
                onClick={() => reload.mutate(useWorkspace.getState().user?.id)}>载入最新信息</Button>
            </div>}
            <ErrorNotice error={reload.error || save.error || readError}/>
            {canManage && <div className="project-info-footer">
              <Button type="submit" variant="outline" size="md" busy={save.isPending} disabled={!writable}>保存信息</Button>
            </div>}
          </form>
        </section>
        <ProjectStatisticsSection projectId={project.id}/>
      </div>
      <aside className="project-info-aside">
        <section className="project-info-section" aria-labelledby="project-inheritance-heading">
          <h2 className="project-info-heading" id="project-inheritance-heading">所属项目集</h2>
          <dl className="project-info-facts">
            <div><dt>项目集</dt><dd>{workId ? <Link to="/project-sets/$projectSetId" params={{ projectSetId: workId }}>
              {work?.name || "查看项目集"}</Link> : "—"}</dd></div>
            <div><dt>语言</dt><dd>{language(work?.source_language || project.source_language)} → {language(work?.target_language || detail.targets[0]?.language_code || "")}</dd></div>
          </dl>
        </section>
      </aside>
    </div>
  </div>;
}
