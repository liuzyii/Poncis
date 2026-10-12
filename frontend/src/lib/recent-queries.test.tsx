import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { useRecentProjects } from "./queries";
import { useWorkspace } from "./store";
import type { User } from "./types";

afterEach(()=>{vi.restoreAllMocks();useWorkspace.getState().reset();localStorage.clear()});
it("isolates recent edits by account and team when an old response arrives late",async()=>{
 let finishOld!:(r:Response)=>void;
 const fetcher=vi.spyOn(globalThis,"fetch").mockImplementation(async path=>{
  if(String(path).includes("team_id=one"))return new Promise<Response>(resolve=>{finishOld=resolve});
  const name=useWorkspace.getState().user?.id==="alice"?"Alice team two":"Bob team two";
  return new Response(JSON.stringify([{id:name,name}]));
 });
 const client=new QueryClient({defaultOptions:{queries:{retry:false}}});
 function Probe(){const q=useRecentProjects();return <div>{q.isSuccess&&!q.error&&q.data.map(p=><span key={p.id}>{p.name}</span>)}</div>}
 useWorkspace.getState().setUser({id:"alice"} as User);useWorkspace.getState().setActiveTeam("one");
 render(<QueryClientProvider client={client}><Probe/></QueryClientProvider>);
 await waitFor(()=>expect(fetcher).toHaveBeenCalled());
 act(()=>useWorkspace.getState().setActiveTeam("two"));expect(await screen.findByText("Alice team two")).toBeTruthy();
 await act(async()=>finishOld(new Response(JSON.stringify([{id:"old",name:"Old team"}]))));
 expect(screen.queryByText("Old team")).toBeNull();
 act(()=>{useWorkspace.getState().setUser({id:"bob"} as User);useWorkspace.getState().setActiveTeam("two")});
 expect(screen.queryByText("Alice team two")).toBeNull();expect(await screen.findByText("Bob team two")).toBeTruthy();
 expect(client.getQueryData(["recent-projects","alice","two"])).toBeTruthy();
 expect(client.getQueryData(["recent-projects","bob","two"])).toBeTruthy();
});
