import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ProjectSetsPage, ProjectSetPage } from "./project-sets";
import { TermTablesPage } from "./term-tables";

const fixtures=vi.hoisted(()=>({
 sets:[{id:"work",team_id:"team",name:"东京故事",source_language:"ja",target_language:"zh-TW",version:1}],
 projects:[{id:"chapter-one",project_set_id:"work",name:"第01话",status:"active"},{id:"chapter-two",project_set_id:"work",name:"第02话",status:"active"}],
 permissions: [] as string[],
}));
vi.mock("../lib/queries",()=>({useProjectSet:()=>({isSuccess:true,data:{project_set:fixtures.sets[0],permissions:fixtures.permissions}}),useProjectSets:()=>({data:fixtures.sets}),useProjects:()=>({data:fixtures.projects}),useMyTeam:()=>({data:{id:"team"}}),useProject:()=>({data:{targets:[]}})}));
vi.mock("@tanstack/react-router",()=>({useParams:()=>({projectSetId:"work"}),useSearch:()=>({}),useNavigate:()=>vi.fn(),Link:({to,params,children,...props}:any)=><a href={Object.entries(params||{}).reduce((url,[key,value])=>url.replace(`$${key}`,String(value)),to)} {...props}>{children}</a>}));
vi.mock("../lib/term-queries",()=>({useTermBase:()=>({isSuccess:true,data:{id:"series",project_set_id:"work",source_language:"ja",target_language:"zh-TW"}}),refreshTermQueries:vi.fn()}));
vi.mock("../lib/api",()=>({listAll:async()=>[],api:vi.fn()}));
function mount(content:React.ReactNode){return render(<QueryClientProvider client={new QueryClient({defaultOptions:{queries:{retry:false}}})}>{content}</QueryClientProvider>)}
beforeEach(() => {
 sessionStorage.clear();
 fixtures.projects=[{id:"chapter-one",project_set_id:"work",name:"第01话",status:"active"},{id:"chapter-two",project_set_id:"work",name:"第02话",status:"active"}];
 fixtures.permissions = [];
 // Navigation assertions do not bring lazy progress rows into view.
 vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} });
});
afterEach(() => vi.unstubAllGlobals());

it("opens every chapter under its work, restores expansion and finds a chapter inside a collapsed work",()=>{
 fixtures.projects.push(...Array.from({length:6},(_,index)=>({id:`chapter-${index+3}`,project_set_id:"work",name:`第${String(index+3).padStart(2,"0")}话`,status:"active"})));
 fixtures.projects.push({id:"chapter-9",project_set_id:"work",name:"第09话",status:"archived"});
 const view=mount(<ProjectSetsPage/>);
 fireEvent.click(screen.getByRole("button",{name:"展开东京故事"}));
 expect(screen.getByRole("link",{name:"第01话"}).getAttribute("href")).toBe("/projects/chapter-one");
 expect(screen.getAllByRole("link",{name:/^第\d{2}话$/})).toHaveLength(8);
 expect(screen.getByRole("link",{name:"第08话"}).getAttribute("href")).toBe("/projects/chapter-8");
 expect(screen.queryByRole("link",{name:/^第09话/})).toBeNull();
 expect(screen.queryByRole("link",{name:/查看全部/})).toBeNull();
 view.unmount();
 mount(<ProjectSetsPage/>);
 expect(screen.getByRole("button",{name:"收起东京故事"}).getAttribute("aria-expanded")).toBe("true");
 expect(screen.getAllByRole("link",{name:/^第\d{2}话$/})).toHaveLength(8);
 fireEvent.click(screen.getByRole("button",{name:"收起东京故事"}));
 expect(screen.queryByRole("link",{name:"第01话"})).toBeNull();
 fireEvent.change(screen.getByLabelText("搜索项目集"),{target:{value:"第02话"}});
 expect(screen.getByRole("link",{name:"东京故事"})).toBeTruthy();
 expect(screen.getByRole("link",{name:"第02话"}).getAttribute("href")).toBe("/projects/chapter-two");
 expect(screen.queryByRole("link",{name:"第01话"})).toBeNull();
 fireEvent.change(screen.getByLabelText("搜索项目集"),{target:{value:"第09话"}});
 expect(screen.getByRole("link",{name:/^第09话/}).getAttribute("href")).toBe("/projects/chapter-9");
});

it("opens one work's terms inside the work without a table selector or chapter hierarchy",async()=>{
 mount(<TermTablesPage/>);
 expect(await screen.findByText(/东京故事/)).toBeTruthy();
 const back=screen.getByRole("link",{name:/返回项目集|东京故事|项目集/});
 expect(back.getAttribute("href")).toBe("/project-sets/work");
 expect(screen.queryByRole("navigation",{name:"术语库列表"})).toBeNull();
 expect(screen.queryByText("系列术语")).toBeNull();expect(screen.queryByText("第01话")).toBeNull();expect(screen.queryByText("第02话")).toBeNull();
 expect(screen.queryByRole("combobox")).toBeNull();expect(screen.queryByText("未分组")).toBeNull();
});

it.each<[string, string[]]>([
  ["普通成员", ["project.read"]],
  ["项目管理员", ["project.read", "project.manage"]],
])("为%s显示有文字说明的返回和设置入口，语言保持只读", (_role, permissions) => {
  fixtures.permissions = permissions;
  mount(<ProjectSetPage />);
  const back = screen.getByRole("link", { name: "返回项目集" });
  const settings = screen.getByRole("link", { name: "设置" });
  expect(back.getAttribute("href")).toBe("/projects");
  expect(settings.getAttribute("href")).toBe("/project-sets/work/settings");
  const header = screen.getByRole("heading", { name: "东京故事" }).closest("header")!;
  expect(within(header).getByRole("group", { name: "翻译语言：日语 → 繁体中文" })).toBeTruthy();
  expect(within(header).queryByRole("link")).toBeNull();
  expect(within(header).queryByRole("button")).toBeNull();
  const actions = screen.getByRole("group", { name: "项目集操作" });
  expect(within(actions).getByRole("link", { name: "设置" })).toBe(settings);
  expect(within(actions).getByRole("link", { name: "术语表" }).getAttribute("href")).toBe("/project-sets/work/terms");
  const create = within(actions).getByRole("button", { name: "新建" });
  const search = screen.getByRole("searchbox", { name: "搜索项目" });
  expect(actions.compareDocumentPosition(search) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  expect(search.compareDocumentPosition(screen.getByRole("tablist", { name: "项目筛选" })) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  expect((create as HTMLButtonElement).disabled).toBe(true);
  expect(back.closest("header")).toBeNull();
  expect(screen.queryByRole("combobox")).toBeNull();
});

it("创建权限只启用列表操作里的新建项目，保留相同的设置与术语入口", () => {
  fixtures.permissions = ["project.read", "project.create"];
  mount(<ProjectSetPage />);
  expect((screen.getByRole("button", { name: "新建" }) as HTMLButtonElement).disabled).toBe(false);
  expect(screen.getByRole("link", { name: "设置" }).getAttribute("href")).toBe("/project-sets/work/settings");
  expect(screen.getByRole("link", { name: "术语表" }).getAttribute("href")).toBe("/project-sets/work/terms");
});
