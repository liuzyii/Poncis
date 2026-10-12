import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import "./automation-help.css";

// Hover and keyboard focus share one explanation layer without moving command focus.
let activeHelp: { id: string; close: () => void } | null = null;

/** Disabled commands keep a keyboard stop for their explanation, without becoming executable. */
export function AutomationHelp({ label, description, disabled = false, children }: {
  label: string;
  description: string;
  disabled?: boolean;
  children: (descriptionId: string) => ReactNode;
}) {
  const id = useId(), anchor = useRef<HTMLSpanElement>(null), tooltip = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false), [position, setPosition] = useState({ left: 12, top: 12 });
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const clearClose = () => { if (closeTimer.current) clearTimeout(closeTimer.current); closeTimer.current = null; };
  const dismiss = () => {
    clearClose();
    if (activeHelp?.id === id) activeHelp = null;
    setOpen(false);
  };
  const reveal = () => {
    clearClose();
    if (activeHelp?.id !== id) activeHelp?.close();
    activeHelp = { id, close: dismiss };
    setOpen(true);
  };
  const leave = () => {
    if (anchor.current?.contains(document.activeElement)) return;
    clearClose();
    closeTimer.current = setTimeout(dismiss, 150);
  };
  useEffect(() => () => {
    clearClose();
    if (activeHelp?.id === id) activeHelp = null;
  }, [id]);
  useLayoutEffect(() => {
    if (!open) return;
    const update = () => {
      const bounds = anchor.current?.getBoundingClientRect(), panel = tooltip.current?.getBoundingClientRect();
      if (!bounds || !panel) return;
      const width = document.documentElement.clientWidth || window.innerWidth;
      const height = document.documentElement.clientHeight || window.innerHeight;
      const below = bounds.bottom + 8;
      setPosition({
        left: Math.max(12, Math.min(bounds.left, width - panel.width - 12)),
        top: Math.max(12, Math.min(below + panel.height <= height - 12 ? below : bounds.top - panel.height - 8, height - panel.height - 12)),
      });
    };
    update();
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => { window.removeEventListener("resize", update); window.removeEventListener("scroll", update, true); };
  }, [open, description]);
  useEffect(() => {
    if (!open) return;
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") dismiss(); };
    document.addEventListener("keydown", escape);
    return () => document.removeEventListener("keydown", escape);
  }, [open]);
  return <>
    <span ref={anchor} className="automation-help" tabIndex={disabled ? 0 : undefined}
      role={disabled ? "group" : undefined} aria-label={disabled ? `${label}说明` : undefined}
      aria-describedby={disabled ? id : undefined}
      onPointerEnter={reveal} onPointerLeave={leave}
      onFocusCapture={reveal}
      onBlurCapture={event => { if (!event.currentTarget.contains(event.relatedTarget)) dismiss(); }}>
      {children(id)}
    </span>
    {open && createPortal(<div ref={tooltip} id={id} role="tooltip" className="automation-help-tooltip" style={position}
      onPointerEnter={reveal} onPointerLeave={leave}>
      <strong>{label}</strong><p>{description}</p>
    </div>, document.body)}
  </>;
}
