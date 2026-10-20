import { type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { discardTermProposals } from "./term-drafts";
import { useTermTaskResults } from "./term-task-results";
import { useWorkspace } from "./store";
const json = (value: unknown) => new Response(JSON.stringify(value));
const proposal = { source: "東京", target: "东京", tip: "地名", type: 2 };
const run = {
  id: "run",
  queued_at: "2026-10-19T00:00:00Z",
  kind: "terms",
  status: "running",
  counts: { succeeded: 1 },
};
const task = {
  id: "term-task",
  queued_at: "2026-10-19T00:00:00Z",
  group_id: "run",
  project_id: "chapter",
  status: "succeeded",
  result: {
    base_id: "bank",
    proposals: [proposal],
    conflicts: [],
    existed: 0,
    filtered: 0,
  },
};
beforeEach(() => {
  useWorkspace.getState().reset();
  useWorkspace.setState({
    user: {
      id: "member",
      name: "成员",
      email: "m@b.c",
      admin: false,
      disabled: false,
      is_placeholder: false,
    },
    activeTeamId: "team",
    draftHydrationReady: true,
  });
});
afterEach(() => vi.restoreAllMocks());
function mount() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return renderHook(() => useTermTaskResults("work", "bank", true), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  });
}
function serve(result = task, saved:unknown[] = []) {
  return vi
    .spyOn(globalThis, "fetch")
    .mockImplementation(async (input) =>
      String(input).startsWith("/api/tasks?")
        ? json({ items: [run] })
        : String(input).startsWith("/api/tasks/run?")
          ? json({
              group: run,
              items: [
                {
                  task_id: "term-task",
                  project_id: task.project_id,
                  queued_at: "2026-10-19T00:00:00Z",
                  kind: "terms",
                  status: "succeeded",
                  available: true,
                },
              ],
            })
          : String(input).startsWith("/api/term-bases/bank/terms")
            ? json(saved)
            : json(result),
    );
}
it("receives completed term results once and never reopens reviewed candidates", async () => {
  useWorkspace.setState({ receivedResults: {
    "member:team:terms:term-task": { received: true },
    "member:team:terms:term-task:2026-10-18T00:00:00Z": { received: true },
  } });
  const fetch = serve(),
    hook = mount(),
    key = "member:team:chapter:terms";
  await waitFor(() =>
    expect(useWorkspace.getState().termDrafts[key]?.proposals).toHaveLength(1),
  );
  const draft = useWorkspace.getState().termDrafts[key];
  act(() =>
    useWorkspace
      .getState()
      .setTermDraft(key, {
        ...draft,
        proposals: [{ ...draft.proposals[0], target: "人工新译", type: 6 }],
      }),
  );
  await act(async () => {
    await hook.result.current.refetch();
  });
  expect(useWorkspace.getState().termDrafts[key].proposals[0]).toMatchObject({
    target: "人工新译",
    type: 6,
  });
  await act(async () => {
    discardTermProposals(useWorkspace.getState().termDrafts[key]);
    await hook.result.current.refetch();
  });
  expect(useWorkspace.getState().termDrafts[key]).toBeUndefined();
  expect(
    fetch.mock.calls.filter(([path]) => String(path).includes("/term-tasks/")),
  ).toHaveLength(1);
  expect(
    fetch.mock.calls.some(([, options]) => options?.method === "POST"),
  ).toBe(false);
});
it("preserves conflict-only evidence in an ordinary local candidate", async () => {
  const conflict = {
    source: "東京",
    existing: "东京",
    proposed: "东经",
    unconfirmed: true,
  };
  serve({
    ...task,
    result: { ...task.result, proposals: [], conflicts: [conflict] as never[] },
  });
  const hook = mount();
  await waitFor(() => expect(hook.result.current.isSuccess).toBe(true));
  expect(
    useWorkspace.getState().termDrafts["member:team:chapter:terms"].proposals,
  ).toEqual([
    expect.objectContaining({ source: "東京", target: "东京", conflict }),
  ]);
});
it("does not restore a stale task proposal that is already saved, or a disagreement already resolved in the current table",async()=>{
 const conflict={source:"東京",existing:"旧译",proposed:"东京"};
 serve({...task,result:{...task.result,conflicts:[conflict] as never[]}},[{...proposal,id:"saved",term_base_id:"bank"}]);
 const hook=mount();
 await waitFor(()=>expect(hook.result.current.isSuccess).toBe(true));
 expect(useWorkspace.getState().termDrafts).toEqual({});
 expect(useWorkspace.getState().receivedResults["member:team:terms:term-task:2026-10-19T00:00:00Z"]).toEqual({received:true});
});
it("leaves a result recoverable when reading the current table fails",async()=>{
 let fail=true;
 const fetch=serve();
 const fallback=fetch.getMockImplementation()!;
 fetch.mockImplementation((input,options)=>String(input).startsWith("/api/term-bases/bank/terms")&&fail
  ?Promise.resolve(new Response('{"error":{"code":"unavailable"}}',{status:503})):fallback(input,options));
 const hook=mount();
 await waitFor(()=>expect(hook.result.current.isError).toBe(true));
 expect(useWorkspace.getState().receivedResults).toEqual({});
 expect(useWorkspace.getState().termDrafts).toEqual({});
 fail=false;
 await act(async()=>{await hook.result.current.refetch();});
 await waitFor(()=>expect(useWorkspace.getState().termDrafts["member:team:chapter:terms"]?.proposals).toHaveLength(1));
});
it("shares one current table read among completed chapter results in a recovery pass",async()=>{
 const second={...task,id:"another-task",project_id:"later",result:{...task.result,proposals:[{...proposal,source:"大阪"}]}},
  group={...run,counts:{succeeded:2}};
 const fetch=vi.spyOn(globalThis,"fetch").mockImplementation(async(input)=>{
  const path=String(input);
  if(path.startsWith("/api/tasks?"))return json({items:[group]});
  if(path.startsWith("/api/tasks/run?"))return json({group,items:[task,second].map(item=>({task_id:item.id,project_id:item.project_id,queued_at:item.queued_at,kind:"terms",status:"succeeded",available:true}))});
  if(path.startsWith("/api/term-bases/bank/terms"))return json([]);
  return json(path.endsWith("another-task")?second:task);
 });
 const hook=mount();
 await waitFor(()=>expect(hook.result.current.isSuccess).toBe(true));
 expect(Object.values(useWorkspace.getState().termDrafts)).toHaveLength(2);
 expect(fetch.mock.calls.filter(([path])=>String(path).startsWith("/api/term-bases/bank/terms"))).toHaveLength(1);
});
it("does not accept a late table read into a new login lifetime",async()=>{
 let finish!:(response:Response)=>void;
 const pending=new Promise<Response>(resolve=>{finish=resolve;}),fetch=serve(),fallback=fetch.getMockImplementation()!;
 fetch.mockImplementation((input,options)=>String(input).startsWith("/api/term-bases/bank/terms")?pending:fallback(input,options));
 mount();
 await waitFor(()=>expect(fetch.mock.calls.some(([path])=>String(path).startsWith("/api/term-bases/bank/terms"))).toBe(true));
 act(()=>{
  const user=useWorkspace.getState().user!;
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser(user);
 });
 await act(async()=>{finish(json([]));await pending;});
 expect(useWorkspace.getState().termDrafts).toEqual({});
 expect(useWorkspace.getState().receivedResults).toEqual({});
});
