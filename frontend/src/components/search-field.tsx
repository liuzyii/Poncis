import { Search, X } from "lucide-react";
import { useRef, type InputHTMLAttributes } from "react";

/** Shared, labelled search with a visible boundary and keyboard-friendly clearing. */
export function SearchField({value,onValueChange,label,placeholder,...props}: Omit<InputHTMLAttributes<HTMLInputElement>,"value"|"onChange"|"type"> & {
  value:string;
  onValueChange:(value:string)=>void;
  label:string;
}) {
  const input=useRef<HTMLInputElement>(null);
  const clear=()=>{onValueChange("");input.current?.focus()};
  return <div className="search-field">
    <Search size={16} aria-hidden="true"/>
    <input {...props} ref={input} type="search" aria-label={label} placeholder={placeholder||`${label}…`} value={value}
      onChange={e=>onValueChange(e.target.value)} onKeyDown={e=>{props.onKeyDown?.(e);if(e.key==="Escape"&&value&&!e.defaultPrevented&&!e.nativeEvent.isComposing){e.preventDefault();e.stopPropagation();clear()}}}/>
    {value&&<button type="button" className="search-clear" aria-label={`清空${label}`} onClick={clear}><X size={14}/></button>}
  </div>;
}
