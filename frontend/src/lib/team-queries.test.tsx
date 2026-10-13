import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useProjects, useProjectSet } from "./queries";
import { useWorkspace } from "./store";
import type { Project } from "./types";

afterEach(()=>{vi.restoreAllMocks();useWorkspace.getState().reset()});
it("orders the complete project list by creation across cursor pages without changing cached API order", async () => {
 const project = (id: string, created_at: string): Project => ({
  id, name: `项目 ${id}`, created_at, team_id: "one", project_set_id: "work", description: "", source_language: "ja", tags: [], status: "active", version: 1,
 });
 const first = [project("1", "2026-10-03T00:00:00Z"), project("2", "2026-10-05T00:00:00Z")];
 const second = [project("4", "2026-10-12T00:00:00Z"), project("5", ""),
  project("9007199254740992", "2026-10-05T00:00:00Z"), project("9007199254740993", "2026-10-05T00:00:00Z")];
 let finishSecond!: (response: Response) => void;
 const fetcher = vi.spyOn(globalThis, "fetch").mockImplementation(async path => new URL(String(path), location.origin).searchParams.has("after")
  ? new Promise<Response>(resolve => { finishSecond = resolve; })
  : new Response(JSON.stringify(first), { headers: { "X-Next-Cursor": "2" } }));
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 function Probe() { const query = useProjects(); return query.isPending ? <span>载入中</span> : <ol>{query.data?.map(p => <li key={p.id}>{p.name}</li>)}</ol>; }
 useWorkspace.getState().setActiveTeam("one");
 render(<QueryClientProvider client={client}><Probe /></QueryClientProvider>);
 await waitFor(() => expect(finishSecond).toBeDefined());
 expect(screen.queryByRole("listitem")).toBeNull();
 await act(async () => finishSecond(new Response(JSON.stringify(second))));
 await waitFor(() => expect(screen.getAllByRole("listitem").map(item => item.textContent)).toEqual([
  "项目 4", "项目 9007199254740993", "项目 9007199254740992", "项目 2", "项目 1", "项目 5",
 ]));
 expect(new URL(String(fetcher.mock.calls[1][0]), location.origin).searchParams.get("after")).toBe("2");
 expect(client.getQueryData<Project[]>(["projects", "one"])?.map(p => p.id)).toEqual([...first, ...second].map(p => p.id));
});
it("does not display an old team's delayed response after switching",async()=>{
 let finishOld:(r:Response)=>void=()=>{};
 const fetcher=vi.spyOn(globalThis,"fetch").mockImplementation(async path=>{
  if(String(path).includes("team_id=one"))return new Promise<Response>(resolve=>{finishOld=resolve});
  return new Response(JSON.stringify([{id:"two-project",name:"第二团队项目"}]));
 });
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
 function Probe(){const projects=useProjects();return <div>{projects.data?.map(p=><span key={p.id}>{p.name}</span>)}</div>}
 useWorkspace.getState().setActiveTeam("one");render(<QueryClientProvider client={client}><Probe/></QueryClientProvider>);
 await waitFor(()=>expect(fetcher).toHaveBeenCalled());
 act(()=>useWorkspace.getState().setActiveTeam("two"));
 expect(await screen.findByText("第二团队项目")).toBeTruthy();
 await act(async()=>finishOld(new Response(JSON.stringify([{id:"one-project",name:"第一团队项目"}]))));
 expect(screen.queryByText("第一团队项目")).toBeNull();expect(screen.getByText("第二团队项目")).toBeTruthy();
 expect(fetcher.mock.calls.every(([path])=>String(path).includes("team_id="))).toBe(true);
});
it("cancels the previous authorized project-set lookup when the routed set changes", async () => {
 let finishOld!: (response: Response) => void, oldSignal!: AbortSignal;
 const fetcher = vi.spyOn(globalThis, "fetch").mockImplementation(async (path, options) => {
  if (path === "/api/project-sets/old") {
   oldSignal = options?.signal as AbortSignal;
   return new Promise<Response>(resolve => { finishOld = resolve; });
  }
  return new Response(JSON.stringify({ project_set: { id: "new", name: "新作品", team_id: "two" }, permissions: [] }));
 });
 const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
 function Probe({ id }: { id: string }) { const query = useProjectSet(id); return <span>{query.data?.project_set.name}</span>; }
 const view = render(<QueryClientProvider client={client}><Probe id="old" /></QueryClientProvider>);
 await waitFor(() => expect(finishOld).toBeDefined());
 view.rerender(<QueryClientProvider client={client}><Probe id="new" /></QueryClientProvider>);
 await screen.findByText("新作品");
 expect(oldSignal.aborted).toBe(true);
 await act(async () => finishOld(new Response(JSON.stringify({ project_set: { id: "old", name: "旧作品", team_id: "one" }, permissions: [] }))));
 expect(screen.queryByText("旧作品")).toBeNull();
 expect(screen.getByText("新作品")).toBeTruthy();
 expect(fetcher).toHaveBeenCalledTimes(2);
});
