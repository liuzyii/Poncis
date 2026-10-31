import { Link } from "@tanstack/react-router";
import { ListChecks } from "lucide-react";
import type { TaskScope, TaskKind } from "../lib/task-types";
import "./task-navigation.css";

export function TaskScopeLink({
  projectSetId,
  projectId,
  pageId,
  kind,
  label = "任务",
  compact = false,
  variant = "ghost",
}: TaskScope & { kind?: TaskKind; label?: string; compact?: boolean; variant?: "ghost" | "outline" }) {
  return (
    <Link
      to="/tasks"
      search={{ projectSetId, projectId, pageId, kind }}
      className={
        `button button-${variant} ${compact ? "button-sm task-scope-link" : "button-md"}`
      }
    >
      <ListChecks size={16} aria-hidden="true" />{label}
    </Link>
  );
}
