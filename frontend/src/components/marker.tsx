import { useEffect, useRef, useState, type PointerEvent } from "react";
import { useWorkspace } from "../lib/store";
import type { Source } from "../lib/types";

export function Marker({ source, number, selected, editable, onMove }: {
  source: Source;
  number: number;
  selected: boolean;
  editable: boolean;
  onMove: (x: number, y: number) => Promise<void>;
}) {
  const [position, setPosition] = useState({ x: source.x!, y: source.y! });
  const drag = useRef<{
    x: number; y: number; startX: number; startY: number;
    width: number; height: number; pointerId: number;
  } | null>(null);
  useEffect(() => setPosition({ x: source.x!, y: source.y! }), [source.x, source.y, source.version]);
  const movedPoint = (e: PointerEvent<HTMLButtonElement>) => {
    const start = drag.current!;
    return {
      x: Math.min(1, Math.max(0, start.x + (e.clientX - start.startX) / start.width)),
      y: Math.min(1, Math.max(0, start.y + (e.clientY - start.startY) / start.height)),
    };
  };
  const reset = () => {
    drag.current = null;
    setPosition({ x: source.x!, y: source.y! });
  };
  return (
    <button
      className={`marker ${selected ? "marker-selected" : ""}`}
      style={{ left: `${position.x * 100}%`, top: `${position.y * 100}%` }}
      aria-label={`定位第 ${number} 条原文`}
      title={source.content}
      onClick={(e) => {
        e.stopPropagation();
        useWorkspace.getState().selectSource(source.id);
        setTimeout(() => document.getElementById(`source-${source.id}`)?.scrollIntoView({ behavior: "smooth", block: "nearest" }), 0);
      }}
      onPointerDown={(e) => {
        e.stopPropagation();
        if (!editable || e.button !== 0 || drag.current) return;
        const rect = e.currentTarget.closest(".image-sheet")!.getBoundingClientRect();
        if (!rect.width || !rect.height) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        // The badge is above its saved anchor; preserve this offset throughout dragging.
        drag.current = { ...position, startX: e.clientX, startY: e.clientY, width: rect.width, height: rect.height, pointerId: e.pointerId };
      }}
      onPointerMove={(e) => {
        if (drag.current?.pointerId === e.pointerId) setPosition(movedPoint(e));
      }}
      onPointerUp={async (e) => {
        const start = drag.current;
        if (!start || start.pointerId !== e.pointerId) return;
        const changed = Math.hypot(e.clientX - start.startX, e.clientY - start.startY) > 3;
        const p = movedPoint(e);
        drag.current = null;
        if (changed) {
          setPosition(p);
          try { await onMove(p.x, p.y); }
          catch { reset(); }
        } else reset();
      }}
      onPointerCancel={reset}
      onLostPointerCapture={() => { if (drag.current) reset(); }}
    >
      {number}
    </button>
  );
}
