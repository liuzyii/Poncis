import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { NewSourceDialog } from "./new-source-dialog";
import { NoticeProvider } from "./ui";
import { useWorkspace } from "../lib/store";

beforeEach(()=>{
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(()=>vi.restoreAllMocks());
function mount(order=5,x=0.4,y=0.5){
  const client=new QueryClient({defaultOptions:{mutations:{retry:false}}}),onClose=vi.fn(),onSaved=vi.fn();
  return {...render(<QueryClientProvider client={client}><NoticeProvider><NewSourceDialog source={{x,y}} pageId="version" fileKind="image" order={order} onSaved={onSaved} onClose={onClose}/></NoticeProvider></QueryClientProvider>),client,onClose,onSaved};
}

it("restores pending original text, order and marker coordinates after returning",async()=>{
  vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response('{"id":"new-source"}'));
  const first=mount();
  fireEvent.change(screen.getByLabelText("原文"),{target:{value:"未保存の原文\n次の行"}});
  fireEvent.change(screen.getByRole("spinbutton",{name:"条目顺序"}),{target:{value:"7"}});
  first.unmount();
  const second=mount(9,0.8,0.9),invalidate=vi.spyOn(second.client,"invalidateQueries");
  expect((screen.getByLabelText("原文") as HTMLTextAreaElement).value).toBe("未保存の原文\n次の行");
  expect((screen.getByRole("spinbutton",{name:"条目顺序"}) as HTMLInputElement).value).toBe("7");
  fireEvent.click(screen.getByRole("button",{name:"保存条目"}));
  await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
  await waitFor(()=>expect(invalidate).toHaveBeenCalledWith({queryKey:["recent-projects"]}));
  expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toEqual({raw:"未保存の原文\n次の行",order:7,position_type:"inside",x:0.4,y:0.5});
});

it("explicit cancellation discards only the pending original form",()=>{
  const first=mount();
  fireEvent.change(screen.getByLabelText("原文"),{target:{value:"取消的原文"}});
  fireEvent.click(screen.getByRole("button",{name:"取消"}));
  expect(first.onClose).toHaveBeenCalledOnce();
  first.unmount();
  mount(8);
  expect((screen.getByLabelText("原文") as HTMLTextAreaElement).value).toBe("");
  expect((screen.getByRole("spinbutton",{name:"条目顺序"}) as HTMLInputElement).value).toBe("8");
});

it("rounds restored marker coordinates to four decimals before creating a source", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('{"id":"new-source"}'));
  mount(1, .123456789, .987654321);
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toMatchObject({ x: .1235, y: .9877 });
});

it("credits the originating page after navigation without keeping the new page dialog busy", async () => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  const onSavedFirst = vi.fn(), onSavedSecond = vi.fn(), onCloseSecond = vi.fn();
  const first = { x: .2, y: .3 }, second = { x: .7, y: .8 };
  const content = (pageId: string, source: typeof first, onSaved: typeof onSavedFirst, onClose = vi.fn()) =>
    <QueryClientProvider client={client}><NoticeProvider><NewSourceDialog pageId={pageId} source={source}
      fileKind="image" order={1} onSaved={onSaved} onClose={onClose}/></NoticeProvider></QueryClientProvider>;
  const view = render(content("first", first, onSavedFirst));
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "第一页原文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(finish).toBeDefined());
  view.rerender(content("second", second, onSavedSecond, onCloseSecond));
  const wasBusy = (screen.getByRole("button", { name: "保存条目" }) as HTMLButtonElement).disabled;
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "第二页草稿" } });
  finish(new Response(JSON.stringify({ id: "created", page_id: "first", raw: "第一页原文", order: 1 })));
  await waitFor(() => expect(onSavedFirst.mock.calls.length + onSavedSecond.mock.calls.length).toBe(1));
  expect(wasBusy).toBe(false);
  expect(onSavedFirst).toHaveBeenCalledWith(expect.objectContaining({ page_id: "first" }));
  expect(onSavedSecond).not.toHaveBeenCalled();
  expect(onCloseSecond).not.toHaveBeenCalled();
  expect((screen.getByLabelText("原文") as HTMLTextAreaElement).value).toBe("第二页草稿");
  expect(screen.queryByRole("status")).toBeNull();
});

it("does not keep a new login of the same account busy or accept its previous login's receipt", async () => {
  let finish!: (response: Response) => void;
  vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const view = mount();
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "旧登录原文" } });
  fireEvent.click(screen.getByRole("button", { name: "保存条目" }));
  await waitFor(() => expect(finish).toBeDefined());
  const user = useWorkspace.getState().user!;
  act(() => { useWorkspace.getState().reset(); useWorkspace.getState().setUser(user); useWorkspace.getState().setActiveTeam("team"); });
  await waitFor(() => expect((screen.getByRole("button", { name: "保存条目" }) as HTMLButtonElement).disabled).toBe(false));
  fireEvent.change(screen.getByLabelText("原文"), { target: { value: "新登录草稿" } });
  finish(new Response(JSON.stringify({ id: "created", page_id: "version", raw: "旧登录原文", order: 1 })));
  await waitFor(() => expect(view.client.getMutationCache().getAll()[0].state.status).toBe("success"));
  expect(view.onSaved).not.toHaveBeenCalled();
  expect(view.onClose).not.toHaveBeenCalled();
  expect((screen.getByLabelText("原文") as HTMLTextAreaElement).value).toBe("新登录草稿");
  expect(screen.queryByRole("status")).toBeNull();
});
