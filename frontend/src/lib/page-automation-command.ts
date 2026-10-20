import { useCallback, useEffect, useRef } from "react";
import { api } from "./api";
import { taskActive } from "./task-types";
import type { Task } from "./types";

type PageTaskKind = "analysis" | "prefill";
const stopped = () => new DOMException("任务页面已变化", "AbortError");

function pause(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const abort = () => {
      clearTimeout(timer);
      reject(stopped());
    };
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", abort);
      resolve();
    }, 1000);
    if (signal.aborted) abort();
    else signal.addEventListener("abort", abort, { once: true });
  });
}

/** Keep one UI command pending across short HTTP requests, so its original draft
 * baseline and overwrite choice still own the result when inference finishes. */
export function usePageAutomationCommand(scope: string) {
  const request = useRef<{ scope: string; controller: AbortController } | null>(null);
  useEffect(() => () => {
    if (request.current?.scope === scope) request.current.controller.abort();
  }, [scope]);
  return useCallback(async <T extends Task>(
    kind: PageTaskKind,
    pageId: string,
    body: unknown,
    current: () => boolean,
  ): Promise<T> => {
    request.current?.controller.abort();
    const controller = new AbortController(), pending = { scope, controller };
    request.current = pending;
    const active = () => {
      if (controller.signal.aborted || !current()) throw stopped();
    };
    try {
      active();
      let task = await api<T>(`/pages/${pageId}/${kind}`, { method: "POST", body, signal: controller.signal });
      active();
      const id = task.id, queuedAt = task.queued_at;
      while (taskActive(task.status)) {
        if (!id || !queuedAt) throw new Error("任务缺少执行标识，请重新载入。");
        await pause(controller.signal);
        active();
        task = await api<T>(`/${kind}-tasks/${encodeURIComponent(id)}`, { signal: controller.signal });
        active();
        if (task.id !== id || task.queued_at !== queuedAt)
          throw new Error("任务记录已变化，请重新载入。");
      }
      if (task.status === "succeeded" && !task.result)
        throw new Error("任务结果已失效，请重新执行。");
      return task;
    } finally {
      if (request.current === pending) request.current = null;
    }
  }, [scope]);
}
