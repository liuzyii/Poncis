import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { History } from "lucide-react";
import type { RecentProject } from "../lib/types";
import "./recent-projects.css";

// Fallback until the first rendered row can be measured.
const ROW_HEIGHT = 44;

/** Whole rows that fit in the available sidebar space, capped at ten. */
export function recentProjectLimit(
  availableHeight: number,
  rowHeight: number,
): number {
  // A non-positive row height cannot be divided by, so nothing is shown.
  if (!(rowHeight > 0)) return 0;
  const rows = Math.floor(availableHeight / rowHeight);
  if (!Number.isFinite(rows)) return 0;
  return Math.max(0, Math.min(10, rows));
}

/** The server supplies this user's edits in the current team, never the general chapter list. */
export function latestProjects(projects: RecentProject[], limit: number): RecentProject[] {
  if (!(limit > 0)) return [];
  // The caller's array is never reordered in place.
  return [...projects]
    .filter((p) => p.status !== "archived")
    .sort((a, b) => {
      // Timestamps are compared as times, not as text: offsets may differ per row.
      const left = Date.parse(a.last_edited_at),
        right = Date.parse(b.last_edited_at),
        leftAt = Number.isFinite(left) ? left : 0,
        rightAt = Number.isFinite(right) ? right : 0;
      if (leftAt !== rightAt) return rightAt - leftAt;
      if (a.id === b.id) return 0;
      return b.id.localeCompare(a.id, "en", { numeric: true });
    })
    .slice(0, Math.min(10, limit));
}

export function RecentProjects({ projects }: { projects: RecentProject[] }) {
  const box = useRef<HTMLElement | null>(null),
    [limit, setLimit] = useState(10);
  useEffect(() => {
    const element = box.current;
    if (!element) return;
    const measure = () => {
      const first = element.firstElementChild as HTMLElement | null;
      const paddingTop = parseFloat(getComputedStyle(element).paddingTop) || 0;
      setLimit(recentProjectLimit(element.clientHeight - paddingTop, first?.offsetHeight || ROW_HEIGHT));
    };
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(element);
    measure();
    return () => observer?.disconnect();
  }, [projects.length]);
  const all = latestProjects(projects, 10),
    hidden = all.length === 0,
    shown = hidden ? [] : all.slice(0, limit);
  return (
    <nav
      className="sidebar-recent"
      aria-label="历史项目"
      data-empty={hidden}
      ref={box}
    >
      {shown.map(p => (
        <Link key={p.id} className="recent-project-link" to="/projects/$projectId" params={{ projectId: p.id }} aria-label={`${p.project_set_name} · ${p.name}`}>
          <History size={16} aria-hidden="true" />
          <span>{p.name}</span>
        </Link>
      ))}
    </nav>
  );
}
