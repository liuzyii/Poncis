import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { SearchField } from "./search-field";

function Probe(){const [value,setValue]=useState("");return <SearchField label="搜索作品" value={value} onValueChange={setValue}/>}
it("keeps typing controlled and returns focus after clearing",()=>{
 render(<Probe/>);const field=screen.getByRole("searchbox",{name:"搜索作品"}) as HTMLInputElement;
 expect(screen.queryByRole("button",{name:"清空搜索作品"})).toBeNull();
 fireEvent.change(field,{target:{value:"本传"}});expect(field.value).toBe("本传");
 fireEvent.click(screen.getByRole("button",{name:"清空搜索作品"}));expect(field.value).toBe("");expect(document.activeElement).toBe(field);
});
it("clears on Escape without closing a surrounding panel",()=>{
 const outer=vi.fn();render(<div onKeyDown={outer}><Probe/></div>);
 const field=screen.getByRole("searchbox");fireEvent.change(field,{target:{value:"猫"}});fireEvent.keyDown(field,{key:"Escape"});
 expect((field as HTMLInputElement).value).toBe("");expect(outer).not.toHaveBeenCalled();
});
it("does not erase a Japanese composition when Escape cancels the candidate",()=>{
 render(<Probe/>);const field=screen.getByRole("searchbox");fireEvent.change(field,{target:{value:"とうきょう"}});
 fireEvent.keyDown(field,{key:"Escape",isComposing:true});expect((field as HTMLInputElement).value).toBe("とうきょう");
});
