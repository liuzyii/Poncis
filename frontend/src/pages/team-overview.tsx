import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, ChevronRight, Copy, Plus } from "lucide-react";
import { listAll } from "../lib/api";
import { useMyTeam, useProjects, useProjectSets } from "../lib/queries";
import { useWorkspace } from "../lib/store";
import type { Membership } from "../lib/types";
import { Button, Empty, ErrorNotice, Loading, SectionTitle, useNotice } from "../components/ui";
import { CreateTeamDialog } from "../components/create-team";
import "./team-overview.css";

const count = (value: number) => value.toLocaleString("zh-CN");
const date = (value: string) => {
  const parsed = new Date(value);
  return Number.isNaN(parsed.getTime()) ? "—" : parsed.toLocaleDateString("zh-CN");
};

export function TeamOverviewPage() {
  const team = useMyTeam(), projects = useProjects(), sets = useProjectSets(),
    activeTeam = useWorkspace(s => s.activeTeamId), notice = useNotice(),
    [create, setCreate] = useState(false);
  const current = !team.error && team.data?.id === activeTeam ? team.data : undefined;
  const members = useQuery({
    queryKey: ["members", "teams", activeTeam],
    queryFn: ({ signal }) => listAll<Membership>(`/teams/${encodeURIComponent(activeTeam)}/members`, signal),
    enabled: !!current,
  });
  const visibleProjects = projects.error ? undefined : projects.data?.filter(p => p.team_id === activeTeam);
  const visibleSets = sets.error ? undefined : sets.data?.filter(s => s.team_id === activeTeam);
  const recent = (visibleProjects || []).filter(p => p.status !== "archived").slice(0, 6);

  return <div className="page team-overview-page">
    {!current && <SectionTitle title="概览" />}
    <ErrorNotice error={team.error} retry={() => void team.refetch()} />
    {team.isPending || (!team.error && team.data && !current) ? <Loading label="正在载入团队…" /> : current ? <>
      <section className="team-overview-identity" aria-label="当前团队">
        <h1>{current.name}</h1>
        <div className="team-overview-id">
          <span>团队 ID</span><span className="team-overview-id-value">{current.id}</span>
          <Button type="button" variant="ghost" size="sm" aria-label="复制团队 ID" onClick={async () => {
            const id = current.id, account = useWorkspace.getState().user?.id;
            try {
              await navigator.clipboard.writeText(id);
              if (useWorkspace.getState().activeTeamId === id && useWorkspace.getState().user?.id === account) notice("团队 ID 已复制。");
            } catch {
              if (useWorkspace.getState().activeTeamId === id && useWorkspace.getState().user?.id === account) notice("复制失败，请手动选择团队 ID。");
            }
          }}><Copy size={15} aria-hidden="true" /></Button>
        </div>
      </section>
      <div className="team-overview-content">
      <section className="team-overview-recent" aria-labelledby="team-recent-heading">
        <div className="team-overview-section-heading">
          <h2 id="team-recent-heading">最新项目</h2>
          <Link to="/projects" className="button button-link button-md team-overview-all">全部项目集 <ArrowUpRight size={16} aria-hidden="true" /></Link>
        </div>
        <ErrorNotice error={projects.error} retry={() => void projects.refetch()} />
        {projects.isPending ? <Loading label="正在载入项目…" /> : projects.error ? null : recent.length ? <ol className="team-overview-projects">
          {recent.map(p => <li key={p.id}>
            <Link to="/projects/$projectId" params={{ projectId: p.id }} className="team-overview-project">
              <div className="team-overview-project-title"><h3>{p.name}</h3><p>{visibleSets?.find(s => s.id === p.project_set_id)?.name || ""}</p></div>
              <span className="team-overview-project-state">{p.status === "completed" ? "已完成" : "进行中"}</span>
              <time dateTime={p.created_at}>{date(p.created_at)}</time><ChevronRight size={16} aria-hidden="true" />
            </Link>
          </li>)}
        </ol> : <Empty title="暂无项目" description="在项目集中创建项目后，会在这里显示。" />}
      </section>
      <section className="team-overview-summary" aria-label="团队概要">
        <h2>团队概要</h2>
        <dl className="team-overview-counts">
          <div><dt>成员</dt><dd>{members.error || !members.data ? "—" : count(members.data.filter(m => m.active).length)}</dd></div>
          <div><dt>项目集</dt><dd>{visibleSets ? count(visibleSets.length) : "—"}</dd></div>
          <div><dt>项目</dt><dd>{visibleProjects ? count(visibleProjects.length) : "—"}</dd></div>
        </dl>
        {visibleProjects && <p className="team-overview-project-status">
          <span>进行中 <strong>{count(visibleProjects.filter(p => p.status === "active").length)}</strong></span>
          <span>已完成 <strong>{count(visibleProjects.filter(p => p.status === "completed").length)}</strong></span>
          <span>已归档 <strong>{count(visibleProjects.filter(p => p.status === "archived").length)}</strong></span>
        </p>}
        {current.description && <p className="team-overview-description">{current.description}</p>}
        <ErrorNotice error={members.error} retry={() => void members.refetch()} />
        <ErrorNotice error={sets.error} retry={() => void sets.refetch()} />
      </section>
      </div>
    </> : !team.error && <Empty title="尚未加入团队" description="可以申请加入团队、接受邀请，或建立自己的团队。">
      <div className="team-overview-empty-actions">
        <Link to="/settings" search={{ panel: "requests" }} className="button button-outline button-md">加入与邀请</Link>
        <Button variant="outline" size="md" onClick={() => setCreate(true)}><Plus size={16} />建立团队</Button>
      </div>
    </Empty>}
    <CreateTeamDialog open={create} onOpenChange={setCreate} />
  </div>;
}
