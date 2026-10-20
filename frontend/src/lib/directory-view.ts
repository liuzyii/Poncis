import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useWorkspace } from "./store";

interface DirectoryView { search: string; view: "grid" | "list"; filter: string; expanded: string | null; scrollY: number }
const defaults: DirectoryView = { search: "", view: "grid", filter: "all", expanded: null, scrollY: 0 };

/** Navigation preferences are scoped to an account, team and directory, separately from editing drafts. */
export function useDirectoryView(directory: string, ready: boolean) {
  const actor = useWorkspace(state => state.user?.id || ""), team = useWorkspace(state => state.activeTeamId);
  const key = `poncis.directory.${actor}.${team}.${directory}`;
  const read = (): DirectoryView => {
    try {
      const saved = JSON.parse(sessionStorage.getItem(key) || "null");
      return { search: typeof saved?.search === "string" ? saved.search : "", view: saved?.view === "list" ? "list" : "grid",
        filter: ["all", "active", "completed", "archived"].includes(saved?.filter) ? saved.filter : "all",
        expanded: typeof saved?.expanded === "string" ? saved.expanded : null,
        scrollY: Number.isFinite(saved?.scrollY) && saved.scrollY > 0 ? saved.scrollY : 0 };
    } catch { return { ...defaults }; }
  };
  const [snapshot, setSnapshot] = useState(() => ({ key, value: read() }));
  const value = snapshot.key === key ? snapshot.value : read(), latest = useRef(value), restoring = useRef(false);
  latest.current = value;
  const write = (next: DirectoryView) => { try { sessionStorage.setItem(key, JSON.stringify(next)); } catch { /* Navigation still works without browser storage. */ } };
  const update = (patch: Partial<DirectoryView>) => {
    const next = { ...latest.current, ...patch };
    latest.current = next; write(next); setSnapshot({ key, value: next });
  };
  useEffect(() => {
    const record = () => { if (!restoring.current) write({ ...latest.current, scrollY: window.scrollY }); };
    window.addEventListener("scroll", record, { passive: true });
    return () => window.removeEventListener("scroll", record);
  }, [key]);
  useLayoutEffect(() => {
    if (!ready || value.scrollY === 0) return;
    const destination = value.scrollY, container = document.querySelector(".app-main");
    let frame = 0, active = true;
    restoring.current = true;
    const restore = () => { if(active)window.scrollTo({ top: destination, behavior: "instant" }); };
    // Preview dimensions and fonts can arrive after the list data. Keep the restored
    // position through those layout changes until the user interacts with the page.
    const observer = container && typeof ResizeObserver !== "undefined" ? new ResizeObserver(() => {
      if(!active)return;
      cancelAnimationFrame(frame); frame = requestAnimationFrame(restore);
    }) : null;
    const stop = () => { active = false; restoring.current = false; observer?.disconnect(); cancelAnimationFrame(frame); };
    for (const type of ["wheel", "touchstart", "pointerdown", "keydown"]) window.addEventListener(type, stop, { capture: true, once: true, passive: true });
    observer?.observe(container!); restore();
    return () => {
      stop();
      for (const type of ["wheel", "touchstart", "pointerdown", "keydown"]) window.removeEventListener(type, stop, true);
    };
  }, [ready, key]);
  return [value, update] as const;
}
