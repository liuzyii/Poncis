import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useDirectoryView } from "./directory-view";
import { useWorkspace } from "./store";

beforeEach(()=>{
  sessionStorage.clear();useWorkspace.getState().reset();
  useWorkspace.getState().setUser({id:"member",name:"成员",email:"member@example.test",admin:false,disabled:false,is_placeholder:false});
  useWorkspace.getState().setActiveTeam("team");
});
afterEach(()=>{vi.useRealTimers();vi.restoreAllMocks();vi.unstubAllGlobals();});
function Directory({ready}:{ready:boolean}){
  const [view]=useDirectoryView("project:chapter",ready);
  return <main className="app-main"><p>{view.search||"目录"}</p></main>;
}
it("restores after data and late preview sizes arrive, then gives scroll control back to the user",async()=>{
  vi.useFakeTimers();
  sessionStorage.setItem("poncis.directory.member.team.project:chapter",JSON.stringify({search:"封面",scrollY:640,view:"list"}));
  const scroll=vi.spyOn(window,"scrollTo").mockImplementation(()=>{}),disconnect=vi.fn();
  let resized!:()=>void;
  vi.stubGlobal("ResizeObserver",class{constructor(callback:()=>void){resized=callback;}observe(){}disconnect=disconnect;});
  const view=render(<Directory ready={false}/>);
  expect(screen.getByText("封面")).toBeTruthy();expect(scroll).not.toHaveBeenCalled();
  view.rerender(<Directory ready/>);
  expect(scroll).toHaveBeenCalledWith({top:640,behavior:"instant"});
  act(()=>resized());await act(async()=>vi.advanceTimersByTimeAsync(20));
  expect(scroll).toHaveBeenCalledTimes(2);
  fireEvent.wheel(window);expect(disconnect).toHaveBeenCalled();
  act(()=>resized());await act(async()=>vi.advanceTimersByTimeAsync(20));
  expect(scroll).toHaveBeenCalledTimes(2);
});
