import { useWorkspace } from "./store";

export const sessionExpiredEvent = "poncis:session-expired";

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public readonly requestPath?: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}
export interface RequestOptions {
  method?: string;
  body?: unknown;
  key?: string;
  signal?: AbortSignal;
}

async function fetchResponse(path: string, options: RequestOptions = {}) {
  const identityVersion = useWorkspace.getState().identityVersion;
  const headers = new Headers();
  const multipart = options.body instanceof FormData;
  if (options.body !== undefined && !multipart)
    headers.set("Content-Type", "application/json");
  if (options.key) headers.set("Idempotency-Key", options.key);
  const response = await fetch(`/api${path}`, {
    method: options.method || "GET",
    credentials: "same-origin",
    headers,
    signal: options.signal,
    body:
      options.body === undefined
        ? undefined
        : multipart
          ? (options.body as FormData)
          : JSON.stringify(options.body),
  });
  if (!response.ok) {
    const state = useWorkspace.getState();
    if (
      response.status === 401 &&
      path.split("?")[0] !== "/auth/login" &&
      state.user &&
      state.identityVersion === identityVersion
    ) {
      window.dispatchEvent(new CustomEvent(sessionExpiredEvent, { detail: identityVersion }));
    }
    const payload = await response.json().catch(() => null);
    throw new ApiError(
      response.status,
      payload?.error?.code || "request_failed",
      payload?.error?.message || "请求未完成，请稍后重试。",
      path,
    );
  }
  return response;
}
export async function api<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const response = await fetchResponse(path, options);
  return response.status === 204
    ? (undefined as T)
    : (response.json() as Promise<T>);
}
// A single bounded server page; callers keep the cursor instead of refetching all history.
export async function listPage<T>(path: string, signal?: AbortSignal): Promise<{items: T[]; nextCursor: string | null}> {
  const response = await fetchResponse(path, {signal});
  return {items: await response.json() as T[], nextCursor: response.headers.get("X-Next-Cursor") || null};
}
// The backend returns arrays, with a stable pagination cursor in X-Next-Cursor.
export async function listAll<T>(
  path: string,
  signal?: AbortSignal,
): Promise<T[]> {
  let cursor: string | null = null;
  const items: T[] = [];
  const seen = new Set<string>();
  do {
    const url = new URL(`/api${path}`, window.location.origin);
    url.searchParams.set("limit", "500");
    if (cursor) url.searchParams.set("after", cursor);
    const response = await fetchResponse(url.pathname.slice(4) + url.search, {
      signal,
    });
    items.push(...((await response.json()) as T[]));
    const next = response.headers.get("X-Next-Cursor");
    if (next && seen.has(next))
      throw new Error("列表分页没有继续前进，请重新载入。");
    if (next) seen.add(next);
    cursor = next;
  } while (cursor);
  return items;
}
const publicReasons: Record<string, string> = {
  no_saved_original_text: "本话没有可提取的已保存原文，请先提取或填写原文并保存。",
  term_extraction_not_configured: "术语提取服务尚未配置，请联系管理员。",
  term_extraction_timed_out: "术语提取超时，请稍后重试。",
  term_extraction_failed: "术语提取失败，请稍后重试。",
  term_extraction_invalid_result: "术语提取结果异常，请重试。",
  project_page_limit_exceeded: "项目页数超过批量处理上限，请按页面分别执行自动化。",
  current_password_incorrect: "当前密码不正确，请重新输入。",
};

// Localized explanations are display text, never a way to infer the failure reason.
export function localizedApiMessage(error: ApiError): string | undefined {
  if (error.code === "internal_error" || error.code === "request_failed") return undefined;
  return /[\u3400-\u9fff]/.test(error.message) ? error.message : undefined;
}

export function errorMessage(error: unknown) {
  if (error instanceof ApiError) {
    const reason = publicReasons[error.code];
    if (reason) return reason;
    if (error.status === 401) {
      if (error.requestPath?.split("?")[0] === "/auth/login")
        return "邮箱或密码不正确。";
      return error.requestPath
        ? "登录已过期，请重新登录。"
        : "请先登录后再操作。";
    }
    if (error.code === "forbidden") return "当前账号没有这项操作的权限。";
    const localized = localizedApiMessage(error);
    if (localized) return localized;
    if (error.status === 400) return "提交的信息不符合要求，请检查后重试。";
    if (error.status === 403) return "当前账号没有这项操作的权限。";
    if (error.status === 404) return "请求的内容不存在或已无法访问。";
    if (error.status === 409) return "操作与当前状态冲突，请刷新后重新确认。";
    if (error.status === 503)
      return "服务暂不可用，请稍后重试。";
    if (error.status === 429) return "操作过于频繁，请稍后再试。";
    return error.status >= 500 ? "服务出现错误，请稍后重试。" : "请求未完成，请稍后重试。";
  }
  return error instanceof Error ? error.message : "暂时无法完成操作，请重试。";
}
export const operationKey = () => crypto.randomUUID();
