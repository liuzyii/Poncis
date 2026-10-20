import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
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
