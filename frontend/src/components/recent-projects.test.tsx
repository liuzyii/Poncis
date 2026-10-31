import { afterEach, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { RecentProjects, latestProjects, recentProjectLimit } from "./recent-projects";
import type { RecentProject } from "../lib/types";

const project = (id: string, last_edited_at: string, status = "active"): RecentProject => ({
 id,name:id,team_id:"team",description:"",source_language:"ja",version:1,
 project_set_name:"作品",created_at:"2030-01-01T00:00:00Z",last_edited_at,status,
});
vi.mock("@tanstack/react-router",()=>({Link:({children,params,...props}:any)=><a {...props} href={`/projects/${params.projectId}`}>{children}</a>}));
afterEach(()=>{vi.restoreAllMocks();vi.unstubAllGlobals();});

it("uses editing time instead of creation time, ids or completion status, excludes archived projects",()=>{
 const input=[project("zzz","2020-01-01T00:00:00Z"),project("aaa","2026-01-01T00:00:00Z","completed"),project("archived","2028-01-01T00:00:00Z","archived"),project("bbb","2026-01-01T00:00:00Z")];
 const original=[...input];expect(latestProjects(input,10).map(p=>p.id)).toEqual(["bbb","aaa","zzz"]);expect(input).toEqual(original);
});
it("caps at ten and takes the newest eligible projects",()=>{
 const input=Array.from({length:15},(_,i)=>project(String(i).padStart(2,"0"),new Date(2026,0,i+1).toISOString()));
 expect(latestProjects(input,99).map(p=>p.id)).toEqual(["14","13","12","11","10","09","08","07","06","05"]);
 expect(latestProjects(input,3).map(p=>p.id)).toEqual(["14","13","12"]);expect(latestProjects(input,0)).toEqual([]);
});
it("breaks equal edit timestamps by exact descending decimal IDs including values beyond browser integer precision",()=>{
 const date="2026-01-01T00:00:00Z";
 expect(latestProjects([project("9",date),project("10",date),project("9007199254740992",date),project("9007199254740993",date)],10).map(p=>p.id))
  .toEqual(["9007199254740993","9007199254740992","10","9"]);
});
it("fits whole rows into remaining space with a ten item maximum",()=>{
 expect(recentProjectLimit(432,40)).toBe(10);
 expect(recentProjectLimit(211,40)).toBe(5);
 expect(recentProjectLimit(39,40)).toBe(0);
 expect(recentProjectLimit(40,40)).toBe(1);
 expect(recentProjectLimit(0,40)).toBe(0);
 expect(recentProjectLimit(432,0)).toBe(0);
});

it("sorts timestamps across offsets as instants",()=>{
 expect(latestProjects([project("later-looking","2026-01-01T10:00:00+09:00"),project("earlier-looking","2026-01-01T02:00:00Z")],10).map(p=>p.id)).toEqual(["earlier-looking","later-looking"]);
});

it("recovers after empty loading and shrinking without a section heading",()=>{
 let notify!:()=>void;let height=488;
 vi.stubGlobal("ResizeObserver",class {constructor(callback:()=>void){notify=callback}observe(){}disconnect(){}});
 vi.spyOn(HTMLElement.prototype,"clientHeight","get").mockImplementation(function(this: HTMLElement){return this.classList.contains("sidebar-recent")?height:0});
 vi.spyOn(HTMLElement.prototype,"offsetHeight","get").mockImplementation(function(this: HTMLElement){return this.tagName==="A"?44:0});
 const data=Array.from({length:15},(_,i)=>project(String(i).padStart(2,"0"),new Date(2026,0,i+1).toISOString()));
 const view=render(<RecentProjects projects={[]}/>);
 act(()=>notify());expect(screen.queryAllByRole("link")).toHaveLength(0);
 view.rerender(<RecentProjects projects={data}/>);expect(screen.getAllByRole("link")).toHaveLength(10);
 height=150;act(()=>notify());expect(screen.getAllByRole("link")).toHaveLength(3);
 height=40;act(()=>notify());expect(screen.queryAllByRole("link")).toHaveLength(0);
 height=488;act(()=>notify());expect(screen.getAllByRole("link")).toHaveLength(10);
 expect(screen.getAllByRole("link")[0].getAttribute("href")).toBe("/projects/14");
 expect(screen.getAllByRole("link")[0].hasAttribute("title")).toBe(false);
 expect(screen.getByRole("link",{name:"作品 · 14"})).toBeTruthy();
 expect(screen.queryByRole("heading")).toBeNull();
 expect(screen.getByRole("navigation",{name:"历史项目"})).toBeTruthy();
 expect(screen.queryByRole("button")).toBeNull();
 expect(screen.queryByRole("dialog")).toBeNull();
});
