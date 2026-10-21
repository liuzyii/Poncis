import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, errorMessage, listAll, listPage, sessionExpiredEvent } from "./api";
import { useWorkspace } from "./store";
const user = { id: "reader", name: "读者", email: "reader@example.test", admin: false, disabled: false, is_placeholder: false };
beforeEach(() => useWorkspace.getState().reset());
afterEach(() => vi.restoreAllMocks());
describe("HTTP contract", () => {
  it("announces an ordinary request's 401 for the current signed-in identity", async () => {
    useWorkspace.getState().setUser(user);
    const identityVersion = useWorkspace.getState().identityVersion;
    const dispatch = vi.spyOn(window, "dispatchEvent");
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 401 }));
    await expect(api("/projects/8/edits", { method: "POST", body: {} })).rejects.toMatchObject({ status: 401 });
    expect(dispatch).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ type: sessionExpiredEvent, detail: identityVersion }));
  });
  it.each([
    ["/auth/login?returnTo=%2Fprojects", 401],
    ["/projects/8", 503],
  ])("does not expire a session for %s returning %s", async (path, status) => {
    useWorkspace.getState().setUser(user);
    const dispatch = vi.spyOn(window, "dispatchEvent");
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status }));
    await expect(api(path)).rejects.toMatchObject({ status });
    expect(dispatch).not.toHaveBeenCalled();
    expect(useWorkspace.getState().user).toEqual(user);
  });
  it.each(["reader", "other"])("ignores a late 401 after a new login as %s", async id => {
    useWorkspace.getState().setUser(user);
    let finish!: (response: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(() => new Promise(resolve => { finish = resolve; }));
    const dispatch = vi.spyOn(window, "dispatchEvent");
    const request = api("/projects/8");
    useWorkspace.getState().reset();
    useWorkspace.getState().setUser({ ...user, id });
    finish(new Response(null, { status: 401 }));
    await expect(request).rejects.toMatchObject({ status: 401 });
    expect(dispatch).not.toHaveBeenCalled();
    expect(useWorkspace.getState().user?.id).toBe(id);
  });
  it.each([
    ["/auth/login", "邮箱或密码不正确。"],
    ["/projects/8/exports", "登录已过期，请重新登录。"],
  ])("distinguishes authentication failure for %s using the request context", async (path, message) => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(
      JSON.stringify({ error: { code: "unauthorized", message: "Authentication required" } }),
      { status: 401 },
    ));
    const error = await api(path).catch(error => error);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({ status: 401, code: "unauthorized" });
    expect(errorMessage(error)).toBe(message);
  });
  it("does not claim an unknown 401 means an expired session", () => {
    expect(errorMessage(new ApiError(401, "unauthorized", "Authentication required"))).toBe("请先登录后再操作。");
  });
  it("preserves a specific conflict reason without claiming an unrelated action has a saved draft",()=>{
    expect(errorMessage(new ApiError(409,"conflict","这个邮箱已有账号。"))).toBe("这个邮箱已有账号。");
    expect(errorMessage(new ApiError(409,"conflict","Concurrent change or duplicate resource"))).toBe("操作与当前状态冲突，请刷新后重新确认。");
    expect(errorMessage(new ApiError(503,"unavailable","Storage unavailable"))).toBe("服务暂不可用，请稍后重试。");
  });
  it("uses public reason codes independently of the server's English explanation", () => {
    expect(errorMessage(new ApiError(400, "no_saved_original_text", "Original input is empty"))).toBe("本话没有可提取的已保存原文，请先提取或填写原文并保存。");
    expect(errorMessage(new ApiError(400, "project_page_limit_exceeded", "Too many input pages"))).toBe("项目页数超过批量处理上限，请按页面分别执行自动化。");
    expect(errorMessage(new ApiError(400, "invalid_request", "No eligible saved original text"))).toBe("提交的信息不符合要求，请检查后重试。");
    expect(errorMessage(new ApiError(400, "current_password_incorrect", "Current credential rejected"))).toBe("当前密码不正确，请重新输入。");
  });
  it("preserves public Chinese explanations and gives technical failures a safe fallback", () => {
    expect(errorMessage(new ApiError(400, "invalid_request", "图片最多 16 MB，请选择较小的图片。"))).toBe("图片最多 16 MB，请选择较小的图片。");
    expect(errorMessage(new ApiError(503, "unavailable", "识别服务尚未配置，请联系管理员。"))).toBe("识别服务尚未配置，请联系管理员。");
    expect(errorMessage(new ApiError(500, "internal_error", "database credentials: private"))).toBe("服务出现错误，请稍后重试。");
    expect(errorMessage(new ApiError(500, "internal_error", "私有数据库密码"))).toBe("服务出现错误，请稍后重试。");
  });
  it("returns one bounded export page with its server cursor and cancellation signal", async () => {
    const signal = new AbortController().signal;
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response('[{"id":"91"}]', {headers: {"X-Next-Cursor": "91"}}));
    expect(await listPage("/projects/8/exports?limit=50", signal)).toEqual({items: [{id: "91"}], nextCursor: "91"});
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch.mock.calls[0][0]).toBe("/api/projects/8/exports?limit=50");
    expect(fetch.mock.calls[0][1]?.signal).toBe(signal);
  });
  it("uses the HttpOnly cookie and sends a JSON body without storing a token", async () => {
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response(JSON.stringify({ id: "saved" })));
    const body = { pages: [{ page_id: "page", entries: [{ source_id: "source", translation: { content: "正文" } }] }] };
    await api("/projects/project/edits", {
      method: "POST",
      body,
    });
    const [path, request] = fetch.mock.calls[0];
    expect(path).toBe("/api/projects/project/edits");
    expect(request?.credentials).toBe("same-origin");
    expect(new Headers(request?.headers).get("Authorization")).toBeNull();
    expect(JSON.parse(request?.body as string)).toEqual(body);
    expect(localStorage.length).toBe(0);
  });
  it("loads every cursor page instead of silently stopping at the first 200 rows", async () => {
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(
        new Response('[{"id":"a"}]', {
          headers: { "X-Next-Cursor": "cursor-a" },
        }),
      )
      .mockResolvedValueOnce(new Response('[{"id":"b"}]'));
    expect(await listAll("/projects")).toEqual([{ id: "a" }, { id: "b" }]);
    expect(String(fetch.mock.calls[1][0])).toContain("after=cursor-a");
  });
  it("rejects a repeated cursor rather than looping forever", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(
      async () => new Response("[]", { headers: { "X-Next-Cursor": "same" } }),
    );
    await expect(listAll("/projects")).rejects.toThrow("分页");
  });
  it("rejects a cursor cycle across different pages", async () => {
    const fetch = vi.spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(new Response("[]", { headers: { "X-Next-Cursor": "a" } }))
      .mockResolvedValueOnce(new Response("[]", { headers: { "X-Next-Cursor": "b" } }))
      .mockResolvedValueOnce(new Response("[]", { headers: { "X-Next-Cursor": "a" } }))
      .mockResolvedValueOnce(new Response("[]"));
    await expect(listAll("/projects")).rejects.toThrow("分页");
    expect(fetch).toHaveBeenCalledTimes(3);
  });
  it("keeps a real server failure visible and never substitutes sample data", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        '{"error":{"code":"unavailable","message":"Storage unavailable"}}',
        { status: 503 },
      ),
    );
    await expect(api("/projects")).rejects.toMatchObject({
      status: 503,
      code: "unavailable",
    });
    expect(fetch).toHaveBeenCalledOnce();
    expect(vi.mocked(fetch).mock.calls[0][0]).toBe("/api/projects");
  });
  it("uses a browser generated multipart boundary and preserves the upload operation key", async () => {
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response('{"id":"asset"}'));
    const body = new FormData();
    body.set("file", new File(["image"], "a.png", { type: "image/png" }));
    await api("/projects/project/assets", {
      method: "POST",
      key: "operation-key",
      body,
    });
    const request = fetch.mock.calls[0][1];
    expect(request?.body).toBe(body);
    expect(new Headers(request?.headers).get("Content-Type")).toBeNull();
    expect(new Headers(request?.headers).get("Idempotency-Key")).toBe(
      "operation-key",
    );
  });
  it("handles a successful response with no content", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(null, { status: 204 }),
    );
    expect(await api("/auth/logout", { method: "POST" })).toBeUndefined();
  });
});
