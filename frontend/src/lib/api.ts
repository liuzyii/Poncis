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
export function errorMessage(error: unknown) {
  if (error instanceof ApiError) {
    if (error.status === 409)
      return /[\u3400-\u9fff]/.test(error.message)?error.message:"操作与当前状态冲突，请刷新后重新确认。";
    if (error.status === 401) {
      if (error.requestPath?.split("?")[0] === "/auth/login")
        return "邮箱或密码不正确。";
      return error.requestPath
        ? "登录已过期，请重新登录。"
        : "请先登录后再操作。";
    }
    if (error.status === 403) return "当前账号没有这项操作的权限。";
    if (error.status === 503)
      return "服务暂不可用，请稍后重试。";
    if (error.status === 429) return "操作过于频繁，请稍后再试。";
    return error.message;
  }
  return error instanceof Error ? error.message : "暂时无法完成操作，请重试。";
}
export const operationKey = () => crypto.randomUUID();
