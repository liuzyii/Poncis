import { Link, Outlet, useLocation, useNavigate, useParams } from "@tanstack/react-router";
import {
  FolderOpen,
  LayoutDashboard,
  Users,
  ShieldCheck,
  LogOut,
  Menu,
  Settings,
  X,
  ListChecks,
} from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api, ApiError, sessionExpiredEvent } from "../lib/api";
import { useMe, useRecentProjects, useMyTeam, useTeams, useProject, useProjectSet } from "../lib/queries";
import { retryDraftPersistence, useWorkspace } from "../lib/store";
import { Button, ErrorNotice, Loading, Logo, useNotice } from "./ui";
import { TeamSwitcher } from "./team-switcher";
import { RecentProjects } from "./recent-projects";
import { BackLink } from "./back";
import { loginReturn } from "../lib/login-return";

export function AuthLayout() {
  const me = useMe(),
    location = useLocation(),
    navigate = useNavigate(),
    client = useQueryClient(),
    user = useWorkspace((s) => s.user),
    draftHydrationReady = useWorkspace((s) => s.draftHydrationReady),
    setUser = useWorkspace((s) => s.setUser);
  const expired = useRef(false);
  const expireSession = useCallback(() => {
    if (expired.current) return;
    expired.current = true;
    useWorkspace.getState().reset();
    client.clear();
    const returnTo = loginReturn(location.href || location.pathname);
    void navigate({ to: "/login", search: { returnTo }, replace: true });
  }, [client, location.href, location.pathname, navigate]);
  useEffect(() => {
    const expire = (event: Event) => {
      const state = useWorkspace.getState();
      if (state.user && (event as CustomEvent<number>).detail === state.identityVersion)
        expireSession();
    };
    window.addEventListener(sessionExpiredEvent, expire);
    return () => window.removeEventListener(sessionExpiredEvent, expire);
  }, [expireSession]);
  useEffect(() => {
    if (me.error instanceof ApiError && me.error.status === 401) {
      expireSession();
      return;
    }
    if (expired.current || !me.data) return;
    if (user && user.id !== me.data.id) {
      // Another browser tab may have changed the cookie's account. Resource IDs alone
      // cannot identify which account authorized a cached result.
      client.clear();
      client.setQueryData(["me"], me.data);
    }
    setUser(me.data);
  }, [me.data, me.error, user?.id, setUser, client, expireSession]);
  useEffect(() => {
    const prevent = (e: BeforeUnloadEvent) => {
      const state=useWorkspace.getState();
      if (state.draftPersistenceStatus === "saving" || state.draftPersistenceStatus === "error") {
        e.preventDefault();
        e.returnValue = "";
      }
    };
    window.addEventListener("beforeunload", prevent);
    return () => window.removeEventListener("beforeunload", prevent);
  }, []);
  // An unauthenticated initial visit is a redirect, not a failed screen or expired login.
  if (expired.current || (me.error instanceof ApiError && me.error.status === 401))
    return <Loading label="正在转到登录页…" />;
  if (me.isPending || (!me.error && me.data && user?.id !== me.data.id)) return <Loading />;
  if (!draftHydrationReady) return <Loading label="正在恢复本地草稿…" />;
  if (me.isError)
    return (
      <div className="standalone-error">
        <ErrorNotice error={me.error} retry={() => void me.refetch()} />
        <BackLink to="/login">回到登录页</BackLink>
      </div>
    );
  return <Shell />;
}
function Shell() {
  const user = useWorkspace((s) => s.user),
    persistenceError = useWorkspace((s) => s.draftPersistenceError),
    recent = useRecentProjects(),
    team = useMyTeam(),
    teams = useTeams(),
    location = useLocation(),
    navigate = useNavigate(),
    client = useQueryClient(),
    notice = useNotice();
  const route=useParams({strict:false}) as {projectId?:string;projectSetId?:string};
  const routedProject=useProject(route.projectId||""),routedSet=useProjectSet(route.projectSetId||""),activeTeam=useWorkspace(s=>s.activeTeamId);
  const routeScope = [user?.id || "", route.projectId ? `project:${route.projectId}` : route.projectSetId ? `project-set:${route.projectSetId}` : ""].join(":");
  const switchedFrom = useRef<string | null>(null);
  // Route priority requires a successful authorized lookup, never data left over from an error.
  const routeOwnedTeam=(routedProject.isSuccess&&!routedProject.isFetching&&!routedProject.error?routedProject.data?.project.team_id:undefined)||(routedSet.isSuccess&&!routedSet.isFetching&&!routedSet.error?routedSet.data?.project_set.team_id:undefined);
  // A team list only counts when the last attempt succeeded and nothing is in flight: React Query
  // can keep cached data across an error, and that stale list must not move the team.
  const teamsSettled=teams.isSuccess&&!teams.isError&&!teams.error&&!teams.isFetching;
  // Following the route uses that same successful lookup, so stale data cannot move the team.
  useEffect(() => {
    if (switchedFrom.current !== routeScope) switchedFrom.current = null;
    // An explicit choice leaves this route. Its cached or late authorized lookup must
    // not reclaim the team while navigation to the overview is still committing.
    if (switchedFrom.current === routeScope) return;
    if (routeOwnedTeam && routeOwnedTeam !== activeTeam) useWorkspace.getState().setActiveTeam(routeOwnedTeam);
  }, [routeOwnedTeam, activeTeam, routeScope]);
  useEffect(()=>{
    if(activeTeam||!team.data)return;
    // A settled empty list means this account belongs nowhere: never let /me/team re-adopt it.
    if(teamsSettled&&(teams.data?.length??0)===0)return;
    useWorkspace.getState().setActiveTeam(team.data.id);
  },[activeTeam,team.data?.id,teamsSettled,teams.data]);
  // Only a settled, successful list may invalidate the current choice; loading and failure never do.
  useEffect(()=>{
    if(!teamsSettled||!activeTeam)return;
    // A successfully resolved authorized route keeps its team, including legacy direct chapter members.
    if(routeOwnedTeam===activeTeam)return;
    const visible=teams.data||[];
    if(visible.some(t=>t.id===activeTeam))return;
    const fallback=visible.find(t=>t.id===team.data?.id)||visible[0];
    // A settled empty list with no authorized route leaves nothing to belong to.
    useWorkspace.getState().setActiveTeam(fallback?fallback.id:"");
  },[teamsSettled,activeTeam,teams.data,team.data?.id,routeOwnedTeam]);
  const [mobile, setMobile] = useState(false);
  const mobileTrigger=useRef<HTMLButtonElement>(null),mobileSidebar=useRef<HTMLElement>(null),wasMobile=useRef(false);
  useEffect(()=>{
    if(mobile)mobileSidebar.current?.querySelector<HTMLButtonElement>(".mobile-close")?.focus();
    else if(wasMobile.current)mobileTrigger.current?.focus();
    wasMobile.current=mobile;
  },[mobile]);
  useEffect(()=>{
    const resize=()=>{if(window.innerWidth>760)setMobile(false);};
    window.addEventListener("resize",resize);return()=>window.removeEventListener("resize",resize);
  },[]);
  const logout = async () => {
    const actorId = useWorkspace.getState().user?.id;
    try {
      await api("/auth/logout", { method: "POST" });
      if (useWorkspace.getState().user?.id !== actorId) return;
      useWorkspace.getState().reset();
      client.clear();
      void navigate({ to: "/login" });
    } catch (e) {
      notice(e instanceof Error ? e.message : "退出失败，请重试。");
    }
  };
  useEffect(() => setMobile(false), [location.pathname]);
  const editor = location.pathname.includes("/pages/");
  return (
    <div className={`app-shell ${editor ? "editor-shell" : ""}`}>
      {mobile && (
        <button
          className="sidebar-scrim"
          aria-label="关闭导航"
          onClick={() => setMobile(false)}
        />
      )}
      <aside ref={mobileSidebar} id="workspace-navigation" className={`sidebar ${mobile ? "sidebar-open" : ""}`} onKeyDown={event=>{
        if(!mobile)return;
        if(event.key==="Escape"){event.preventDefault();setMobile(false);return;}
        if(event.key!=="Tab")return;
        const controls=Array.from(event.currentTarget.querySelectorAll<HTMLElement>('a[href],button:not(:disabled),[tabindex="0"]'));
        const first=controls[0],last=controls.at(-1);
        if(event.shiftKey&&document.activeElement===first){event.preventDefault();last?.focus();}
        else if(!event.shiftKey&&document.activeElement===last){event.preventDefault();first?.focus();}
      }}>
        <div className="sidebar-brand">
          <Link to="/projects" aria-label="粉本项目首页">
            <Logo compact />
          </Link>
          <Button
            className="mobile-close"
            variant="ghost"
            size="icon"
            onClick={() => setMobile(false)}
            aria-label="关闭导航"
          >
            <X size={20} />
          </Button>
        </div>
        <TeamSwitcher current={teams.data?.find(t=>t.id===activeTeam)||team.data}
          teams={teams.data||[]} onChange={id=>{
            switchedFrom.current = routeScope;
            useWorkspace.getState().setActiveTeam(id);
            void navigate({to:"/overview"});
          }}/>
        <nav className="main-nav" aria-label="主导航">
          <Link to="/overview" activeProps={{ className: "active" }}>
            <LayoutDashboard size={18} />
            <span>概览</span>
          </Link>
          <Link
            to="/projects"
            className={
              location.pathname.startsWith("/projects") ||
              location.pathname.startsWith("/project-sets")
                ? "active"
                : ""
            }
          >
            <FolderOpen size={18} />
            <span>项目集</span>
          </Link>
          <Link to="/tasks" activeProps={{className:"active"}}><ListChecks size={18}/><span>任务</span></Link>
          <Link to="/members" activeProps={{ className: "active" }}>
            <Users size={18} />
            <span>成员与权限</span>
          </Link>
          {user?.admin && <Link to="/site-admin" activeProps={{ className: "active" }}><ShieldCheck size={18} /><span>站点管理</span></Link>}
          <Link to="/settings" activeProps={{ className: "active" }}>
            <Settings size={18} />
            <span>设置</span>
          </Link>
        </nav>
        <RecentProjects projects={recent.isSuccess&&!recent.error ? recent.data || [] : []} />
        <div className="sidebar-user">
          <Link to="/settings" className="sidebar-account" aria-label="账号与团队设置">
            <span className="avatar">{(user?.name || meName()).slice(0, 1)}</span>
            <div>
              <strong title={user?.name || meName()}>{user?.name || meName()}</strong>
              <small>{user?.admin ? "站点管理员" : activeTeam ? "翻译组成员" : "尚未加入团队"}</small>
            </div>
          </Link>
          <Button
            className="sidebar-logout"
            variant="ghost"
            size="icon"
            onClick={() => void logout()}
            title="退出登录"
            aria-label="退出登录"
          >
            <LogOut size={17} />
          </Button>
        </div>
      </aside>
      <main className="app-main" inert={mobile||undefined}>
        <header className="mobile-topbar">
          <button ref={mobileTrigger} className="mobile-menu" aria-label="展开导航" aria-expanded={mobile} aria-controls="workspace-navigation" onClick={()=>setMobile(true)}><Menu size={19}/></button>
          <Link to="/projects" aria-label="粉本首页"><Logo compact/></Link>
        </header>
        {persistenceError && <div className="draft-storage-notice" role="alert">
          <span>{persistenceError}</span>
          <Button variant="outline" size="sm" onClick={() => void retryDraftPersistence()}>重试保留草稿</Button>
        </div>}
        <Outlet />
      </main>
    </div>
  );
}
function meName() {
  return "成员";
}
