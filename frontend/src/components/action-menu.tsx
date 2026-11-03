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
      const viewportWidth = document.documentElement.clientWidth || window.innerWidth, margin = 12;
      const viewportHeight = document.documentElement.clientHeight || window.innerHeight;
      const availableWidth = Math.max(0, viewportWidth - margin * 2);
      const bounds = anchor.getBoundingClientRect();
      popup.style.maxWidth = `${availableWidth}px`;
      popup.style.minWidth = `${Math.min(bounds.width, availableWidth)}px`;
      popup.style.left = "0px";
      const panel = popup.getBoundingClientRect();
      const left = Math.max(margin, Math.min(bounds.left, viewportWidth - margin - panel.width));
      popup.style.left = `${left - bounds.left}px`;
      const below = Math.max(0, viewportHeight - bounds.bottom - margin - 8);
      const above = Math.max(0, bounds.top - margin - 8);
      const openAbove = below < Math.min(popup.scrollHeight || panel.height, 320) && above > below;
      popup.style.top = openAbove ? "auto" : "calc(100% + var(--space-2))";
      popup.style.bottom = openAbove ? "calc(100% + var(--space-2))" : "auto";
      popup.style.maxHeight = `${Math.min(320, openAbove ? above : below)}px`;
    };
    position();
    window.addEventListener("resize", position);
    window.addEventListener("scroll", position, true);
    return () => {
      window.removeEventListener("resize", position);
      window.removeEventListener("scroll", position, true);
    };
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
