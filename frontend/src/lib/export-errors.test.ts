import { expect, it } from "vitest";
import { ApiError, errorMessage } from "./api";
import { exportCreationError, exportFailureMessage } from "./export-errors";

it.each([
  [401, "重新登录"], [403, "没有导出权限"], [404, "返回项目列表确认"], [429, "稍候再试"],
  [503, "导出服务暂不可用"], [500, "发生服务错误"],
])("makes an export admission HTTP %s failure actionable", (status, action) => {
  expect(errorMessage(exportCreationError(new ApiError(Number(status), "failed", "Request failed")))).toContain(action);
});
it("preserves the server's localized page-specific validation explanation", () => {
  const message = "第 2 页第 3 条原文缺少框内/框外类型，请保存修改后再导出。";
  expect(errorMessage(exportCreationError(new ApiError(409, "conflict", message)))).toBe(message);
});
it("distinguishes request-key reuse from a general project state conflict", () => {
  expect(errorMessage(exportCreationError(new ApiError(409, "conflict", "Export key was used with different parameters")))).toContain("另一组参数");
  expect(errorMessage(exportCreationError(new ApiError(409, "conflict", "Page changed")))).toContain("项目内容或导出请求状态已变化");
});
it.each(["storage_failed", "build_failed", "upload_failed", "object_conflict", "commit_failed", "image_unavailable", "unknown"])("gives an actionable export worker failure for %s", code => {
  expect(exportFailureMessage(code)).toMatch(/重新|检查/);
  expect(exportFailureMessage(code)).not.toBe(code);
});
