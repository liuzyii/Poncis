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
  expect(errorMessage(exportCreationError(new ApiError(409, "request_key_reused", "Different request input")))).toBe("导出选项已变更，请刷新页面后重新创建导出。");
  expect(errorMessage(exportCreationError(new ApiError(409, "conflict", "Page changed")))).toContain("项目内容或导出请求状态已变化");
  expect(errorMessage(exportCreationError(new ApiError(409, "conflict", "Export key was used with different parameters")))).toContain("项目内容或导出请求状态已变化");
});
it.each([
  ["export_marker_required", "标记位置"],
  ["export_original_unavailable", "项目文件不可用"],
])("explains export refusal %s using its public code", (code, expected) => {
  expect(errorMessage(exportCreationError(new ApiError(409, code, "Export input cannot be used")))).toContain(expected);
});
it("uses an export-specific fallback when the response lacks a public explanation", () => {
  expect(errorMessage(exportCreationError(new ApiError(409, "request_failed", "请求未完成，请稍后重试。")))).toContain("项目内容或导出请求状态已变化");
  expect(errorMessage(exportCreationError(new ApiError(500, "internal_error", "私有数据库错误")))).toContain("发生服务错误");
});
it.each(["storage_failed", "build_failed", "upload_failed", "object_conflict", "commit_failed", "image_unavailable", "unknown"])("gives an actionable export worker failure for %s", code => {
  expect(exportFailureMessage(code)).toMatch(/重新|检查/);
  expect(exportFailureMessage(code)).not.toBe(code);
});
