import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { BookOpen } from "lucide-react";
import type { RecentProject } from "../lib/types";
import { Dialog } from "./ui";
import "./recent-projects.css";

// The CSS gives one row and the heading these heights; they also act as the first measurement.
const ROW_HEIGHT = 44;
const HEADING_HEIGHT = 48;

/** Rows that fit between the heading and the bottom, capped at ten. */
export function recentProjectLimit(
  availableHeight: number,
  headingHeight: number,
  rowHeight: number,
): number {
  // A non-positive row height cannot be divided by, so nothing is shown.
  if (!(rowHeight > 0)) return 0;
  const rows = Math.floor((availableHeight - headingHeight) / rowHeight);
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
  const box = useRef<HTMLDivElement | null>(null),
    heading = useRef<HTMLButtonElement | null>(null),
    // Measured sizes outlive hiding, so a hidden block can still grow back.
    measured = useRef({ heading: HEADING_HEIGHT, row: ROW_HEIGHT }),
    [limit, setLimit] = useState(10),
    [open, setOpen] = useState(false);
  useEffect(() => {
    const element = box.current;
    if (!element) return;
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(() => {
            // Real boxes include their own outer margins, so the row pitch is honest.
            const first = heading.current?.nextElementSibling as HTMLElement | null,
              headingStyle = heading.current
                ? getComputedStyle(heading.current)
                : null,
              rowStyle = first ? getComputedStyle(first) : null,
              next = {
                heading: heading.current
                  ? heading.current.offsetHeight +
                      parseFloat(headingStyle?.marginTop || "0") +
                      parseFloat(headingStyle?.marginBottom || "0") ||
                    measured.current.heading
                  : measured.current.heading,
                row: first
                  ? first.offsetHeight +
                      parseFloat(rowStyle?.marginTop || "0") +
                      parseFloat(rowStyle?.marginBottom || "0") ||
                    measured.current.row
                  : measured.current.row,
              };
            measured.current = next;            setLimit(
              recentProjectLimit(element.clientHeight, next.heading, next.row),
            );
          });
    observer?.observe(element);
    return () => observer?.disconnect();
  }, []);
  useEffect(() => {
    const element = box.current;
    if (!element) return;
    // Recompute when the list changes; the observed box keeps its own stable flex height.
    const first = heading.current?.nextElementSibling as HTMLElement | null,
      next = {
        heading: heading.current
          ? heading.current.offsetHeight || measured.current.heading
          : measured.current.heading,
        row: first ? first.offsetHeight || measured.current.row : measured.current.row,
      };
    measured.current = next;    setLimit(recentProjectLimit(element.clientHeight, next.heading, next.row));
  }, [projects.length]);
  // Hiding keeps the measured heights, so a later resize can always bring the block back.
  const all = latestProjects(projects, 10),
    hidden = all.length === 0,
    shown = hidden ? [] : all.slice(0, limit);
  return (
    <div
      className="sidebar-recent"
      data-empty={hidden}
      ref={box}
      style={{ flex: "1 1 auto", minHeight: hidden ? 0 : HEADING_HEIGHT }}
    >
      {hidden ? null : (
        <>
          <button type="button" className="recent-projects-heading" ref={heading} onClick={() => setOpen(true)} aria-label="查看最近项目">
            最近项目
          </button>
          {shown.map(p => (
            <Link key={p.id} to="/projects/$projectId" params={{ projectId: p.id }} aria-label={`${p.project_set_name} · ${p.name}`}>
              <BookOpen size={18} strokeWidth={1.5} aria-hidden="true" />
              <span>{p.name}</span>
            </Link>
          ))}
          <Dialog open={open} onOpenChange={setOpen} title="最近项目">
            <ul className="recent-projects-list">
              {all.map(p => <li key={p.id}><Link to="/projects/$projectId" params={{ projectId: p.id }} aria-label={`${p.project_set_name} · ${p.name}`} onClick={() => setOpen(false)}>
                <BookOpen size={18} aria-hidden="true" /><span><strong>{p.name}</strong><small>{p.project_set_name}</small></span>
              </Link></li>)}
            </ul>
          </Dialog>
        </>
      )}
    </div>
  );
}
