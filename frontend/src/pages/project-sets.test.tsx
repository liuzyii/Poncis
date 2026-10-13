import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProjectSetSettingsForm } from "./project-sets";
import { NoticeProvider } from "../components/ui";
import { useWorkspace } from "../lib/store";
import type { ProjectSet } from "../lib/types";

vi.mock("@tanstack/react-router",()=>({Link:({children}:any)=><a>{children}</a>,useNavigate:()=>vi.fn()}));
const projectSet:ProjectSet={id:"work",team_id:"team",name:"作品",description:"作品说明",source_language:"ja",target_language:"zh-CN",version:2};
beforeEach(()=>{
  useWorkspace.getState().reset();
  useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(()=>vi.restoreAllMocks());
function mount(set=projectSet){
  const client=new QueryClient({defaultOptions:{mutations:{retry:false}}});
  const content=(value:ProjectSet)=><ProjectSetSettingsForm projectSet={value} editable languageEditable/>;
  const view=render(content(set),{wrapper:({children})=><QueryClientProvider client={client}><NoticeProvider>{children}</NoticeProvider></QueryClientProvider>});
  return {...view,update:(value:ProjectSet)=>view.rerender(content(value))};
}

it("follows clean metadata refreshes and retains a dirty project-set draft on its saved base version",async()=>{
  vi.spyOn(globalThis,"fetch").mockResolvedValue(new Response(JSON.stringify({...projectSet,name:"核对后的作品",version:4})));
  const view=mount();
  view.update({...projectSet,name:"后台更新",version:3});
  expect(screen.getByDisplayValue("后台更新")).toBeTruthy();
  expect(screen.queryByText("设置已更新，你的修改仍保留。")).toBeNull();
  fireEvent.change(screen.getByLabelText("项目集名称"),{target:{value:"待保存作品"}});
  view.update({...projectSet,name:"另一个后台更新",version:4});
  expect(screen.getByDisplayValue("待保存作品")).toBeTruthy();
  expect((screen.getByRole("button",{name:"保存设置"}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.submit(screen.getByLabelText("项目集名称").closest("form")!);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button",{name:"撤销修改"}));
  fireEvent.change(screen.getByLabelText("项目集名称"),{target:{value:"核对后的作品"}});
  fireEvent.click(screen.getByRole("button",{name:"保存设置"}));
  await waitFor(()=>expect(fetch).toHaveBeenCalledOnce());
  expect(JSON.parse(vi.mocked(fetch).mock.calls[0][1]!.body as string)).toMatchObject({name:"核对后的作品",expected_version:4});
});

it("restores project-set text after leaving and discards it independently",()=>{
  const first=mount();
  fireEvent.change(screen.getByLabelText("说明"),{target:{value:"尚未保存的说明"}});
  first.unmount();
  mount();
  expect(screen.getByDisplayValue("尚未保存的说明")).toBeTruthy();
  fireEvent.click(screen.getByRole("button",{name:"撤销修改"}));
  expect(screen.getByDisplayValue(projectSet.description)).toBeTruthy();
});
