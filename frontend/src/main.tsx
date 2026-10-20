import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { QueryClientProvider } from "@tanstack/react-query";
import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Navigate,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { queryClient } from "./lib/queries";
import { Loading, NoticeProvider } from "./components/ui";
import { AuthLayout } from "./components/shell";
import { BackLink } from "./components/back";
import { taskSearch } from "./lib/task-types";
import "./styles.css";

// Load each screen on demand; the router also preloads it when a link shows intent.
const LoginPage = lazyRouteComponent(() => import("./pages/login"), "LoginPage");
const TeamOverviewPage = lazyRouteComponent(() => import("./pages/team-overview"), "TeamOverviewPage");
const ProjectPage = lazyRouteComponent(() => import("./pages/projects"), "ProjectPage");
const ProjectSetsPage = lazyRouteComponent(() => import("./pages/project-sets"), "ProjectSetsPage");
const ProjectSetPage = lazyRouteComponent(() => import("./pages/project-sets"), "ProjectSetPage");
const ProjectSetInfoPage = lazyRouteComponent(() => import("./pages/project-sets"), "ProjectSetInfoPage");
const ProjectInfoPage = lazyRouteComponent(() => import("./pages/project-info"), "ProjectInfoPage");
const EditorPage = lazyRouteComponent(() => import("./pages/editor"), "EditorPage");
const TermTablesPage = lazyRouteComponent(() => import("./pages/term-tables"), "TermTablesPage");
const MembersPage = lazyRouteComponent(() => import("./pages/members"), "MembersPage");
const SettingsPage = lazyRouteComponent(() => import("./pages/settings"), "SettingsPage");
const ExportsPage = lazyRouteComponent(() => import("./pages/exports"), "ExportsPage");
const SiteAdminPage = lazyRouteComponent(() => import("./pages/site-admin"), "SiteAdminPage");
const TasksPage = lazyRouteComponent(() => import("./pages/tasks"), "TasksPage");

const root = createRootRoute({
  component: () => (
    <NoticeProvider>
      <Outlet />
    </NoticeProvider>
  ),
  notFoundComponent: () => (
    <div className="empty">
      <h1>这一页，还没有故事。</h1>
      <BackLink to="/projects">回到项目</BackLink>
    </div>
  ),
});
const index = createRoute({
  getParentRoute: () => root,
  path: "/",
  component: () => <Navigate to="/overview" replace />,
});
const login = createRoute({
  getParentRoute: () => root,
  path: "/login",
  component: LoginPage,
  validateSearch: (search: Record<string, unknown>): { returnTo?: string } => ({
    returnTo: typeof search.returnTo === "string" ? search.returnTo : undefined,
  }),
});
const auth = createRoute({
  getParentRoute: () => root,
  id: "authenticated",
  component: AuthLayout,
});
const overview = createRoute({ getParentRoute: () => auth, path: "/overview", component: TeamOverviewPage });
const projects = createRoute({
  getParentRoute: () => auth,
  path: "/projects",
  component: ProjectSetsPage,
});
const projectSet=createRoute({getParentRoute:()=>auth,path:"/project-sets/$projectSetId",component:ProjectSetPage});
const projectSetInfo=createRoute({getParentRoute:()=>auth,path:"/project-sets/$projectSetId/settings",component:ProjectSetInfoPage});
// The work's own term page replaces the old global glossary screen.
const terms=createRoute({getParentRoute:()=>auth,path:"/project-sets/$projectSetId/terms",component:TermTablesPage,
  validateSearch:(search:Record<string,unknown>):{projectId?:string;tab?:"pending"}=>({projectId:typeof search.projectId==="string"?search.projectId:undefined,tab:search.tab==="pending"?"pending":undefined})});
const project = createRoute({
  getParentRoute: () => auth,
  path: "/projects/$projectId",
  component: ProjectPage,
});
const projectInfo=createRoute({getParentRoute:()=>auth,path:"/projects/$projectId/settings",component:ProjectInfoPage});
const editor = createRoute({
  getParentRoute: () => auth,
  path: "/projects/$projectId/pages/$pageId",
  component: EditorPage,
});
const members = createRoute({
  getParentRoute: () => auth,
  path: "/members",
  component: MembersPage,
});
const settings = createRoute({
  getParentRoute: () => auth,
  path: "/settings",
  component: SettingsPage,
  validateSearch: (search: Record<string, unknown>): { panel?: "account" | "team" | "requests" } => ({
    panel: search.panel === "account" || search.panel === "team" || search.panel === "requests" ? search.panel : undefined,
  }),
});
const exportsRoute = createRoute({getParentRoute: () => auth, path: "/projects/$projectId/exports", component: ExportsPage});
const siteAdmin = createRoute({getParentRoute: () => auth, path: "/site-admin", component: SiteAdminPage});
const tasksRoute = createRoute({getParentRoute: () => auth, path: "/tasks", component: TasksPage, validateSearch: taskSearch});
export const router = createRouter({
  routeTree: root.addChildren([
    index,
    login,
    auth.addChildren([overview, projects, projectSet, projectSetInfo, terms, project, projectInfo, editor, members, settings, exportsRoute, siteAdmin, tasksRoute]),
  ]),
  defaultPreload: "intent",
  defaultPendingComponent: Loading,
});
declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
