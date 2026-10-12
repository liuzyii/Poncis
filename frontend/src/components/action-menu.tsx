import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import "./action-menu.css";

export function ActionMenu({ label = "更多操作", icon, children }: {
  label?: string;
  icon?: ReactNode;
  children: (close: () => void) => ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null), menu = useRef<HTMLDivElement>(null);
  const focusLast = useRef(false), menuId = useId();
  const close = useCallback(() => setOpen(false), []);
  const items = () => Array.from(menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') || [])
    .filter(item => !item.matches(":disabled") && item.getAttribute("aria-disabled") !== "true" && !item.closest("[hidden]"));
  useLayoutEffect(() => {
    if (!open) return;
    const popup = menu.current!, anchor = root.current!;
    const position = () => {
      const viewportWidth = document.documentElement.clientWidth, margin = 12;
      const availableWidth = Math.max(0, viewportWidth - margin * 2);
      popup.style.maxWidth = `${availableWidth}px`;
      popup.style.minWidth = `${Math.min(200, availableWidth)}px`;
      popup.style.left = "0px";
      const anchorLeft = anchor.getBoundingClientRect().left, popupWidth = popup.getBoundingClientRect().width;
      const left = Math.max(margin, Math.min(anchorLeft, viewportWidth - margin - popupWidth));
      popup.style.left = `${left - anchorLeft}px`;
    };
    position();
    window.addEventListener("resize", position);
    return () => window.removeEventListener("resize", position);
  }, [open]);
  useEffect(() => {
    if (!open) return;
    const available = items();
    for (const item of menu.current?.querySelectorAll<HTMLElement>('[role="menuitem"]') || []) item.tabIndex = -1;
    (available[focusLast.current ? available.length - 1 : 0] || menu.current)?.focus();
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && !root.current?.contains(event.target)) setOpen(false);
    };
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, [open]);
  return <div className="action-menu" ref={root} onBlur={event => {
    if (open && !root.current?.contains(event.relatedTarget as Node | null)) setOpen(false);
  }}>
    <button type="button" className="button button-ghost button-md action-menu-trigger" ref={trigger}
      aria-haspopup="menu" aria-expanded={open} aria-controls={menuId}
      onClick={() => { focusLast.current = false; setOpen(!open); }}
      onKeyDown={event => {
        if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
        event.preventDefault();
        focusLast.current = event.key === "ArrowUp";
        setOpen(true);
      }}>
      {icon}{label}<ChevronDown size={16} aria-hidden="true" />
    </button>
    <div className="action-menu-popup" id={menuId} ref={menu} role="menu" aria-label={label} hidden={!open} tabIndex={-1}
      onKeyDown={event => {
        if (event.key === "Escape") { event.preventDefault(); close(); trigger.current?.focus(); return; }
        if (event.key === "Tab") { setOpen(false); return; }
        const available = items(), index = available.indexOf(document.activeElement as HTMLElement);
        const next = event.key === "Home" ? 0 : event.key === "End" ? available.length - 1 :
          event.key === "ArrowDown" ? (index + 1) % available.length :
          event.key === "ArrowUp" ? (index - 1 + available.length) % available.length : -1;
        if (next >= 0 && available[next]) { event.preventDefault(); available[next].focus(); }
      }}>
      {children(close)}
    </div>
  </div>;
}
