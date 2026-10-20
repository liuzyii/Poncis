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
}: TaskScope & { kind?: TaskKind; label?: string; compact?: boolean }) {
  return (
    <Link
      to="/tasks"
      search={{ projectSetId, projectId, pageId, kind }}
      className={
        compact ? "task-scope-link" : "button button-outline button-md"
      }
    >
      <ListChecks size={compact ? 15 : 16} aria-hidden="true" />
      {label}
    </Link>
  );
}
