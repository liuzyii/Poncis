import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import "./hover-tooltip.css";

// Hover, focus and touch share one portal layer, including inside scrolling panes.
let activeTooltip: { id: string; close: () => void } | null = null;

export function HoverTooltip({ content, children, className = "", tooltipClassName = "", focusableLabel }: {
  content: ReactNode;
  children: (descriptionId: string) => ReactNode;
  className?: string;
  tooltipClassName?: string;
  focusableLabel?: string;
}) {
  const id = useId(), anchor = useRef<HTMLSpanElement>(null), tooltip = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false), [position, setPosition] = useState({ left: 12, top: 12 });
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const clearClose = () => { if (closeTimer.current) clearTimeout(closeTimer.current); closeTimer.current = null; };
  const dismiss = () => {
    clearClose();
    if (activeTooltip?.id === id) activeTooltip = null;
    setOpen(false);
  };
  const reveal = () => {
    clearClose();
    if (activeTooltip?.id !== id) activeTooltip?.close();
    activeTooltip = { id, close: dismiss };
    setOpen(true);
  };
  const leave = () => {
    if (anchor.current?.contains(document.activeElement)) return;
    clearClose();
    closeTimer.current = setTimeout(dismiss, 150);
  };
  useEffect(() => () => {
    clearClose();
    if (activeTooltip?.id === id) activeTooltip = null;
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
  }, [open, content]);
  useEffect(() => {
    if (!open) return;
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") dismiss(); };
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !anchor.current?.contains(event.target) && !tooltip.current?.contains(event.target)) dismiss();
    };
    document.addEventListener("keydown", escape);
    document.addEventListener("pointerdown", outside);
    return () => { document.removeEventListener("keydown", escape); document.removeEventListener("pointerdown", outside); };
  }, [open]);
  return <>
    <span ref={anchor} className={`hover-tooltip ${className}`} tabIndex={focusableLabel ? 0 : undefined}
      role={focusableLabel ? "group" : undefined} aria-label={focusableLabel}
      aria-describedby={focusableLabel ? id : undefined}
      onPointerEnter={reveal} onPointerLeave={leave} onClick={reveal}
      onFocusCapture={reveal}
      onBlurCapture={event => { if (!event.currentTarget.contains(event.relatedTarget)) dismiss(); }}>
      {children(id)}
    </span>
    {open && createPortal(<div ref={tooltip} id={id} role="tooltip" className={`hover-tooltip-content ${tooltipClassName}`} style={position}
      onPointerEnter={reveal} onPointerLeave={leave}>
      {content}
    </div>, document.body)}
  </>;
}
