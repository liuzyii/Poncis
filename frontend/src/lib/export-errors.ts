import { ApiError, localizedApiMessage } from "./api";

/** Keep export admission failures actionable without replacing a specific server explanation. */
export function exportCreationError(error: unknown): unknown {
  if (!(error instanceof ApiError)) {
    return error instanceof TypeError
      ? new Error("未能收到创建导出的响应，请先查看导出记录确认是否已创建，避免重复导出。", { cause: error })
      : error;
  }
  const localized = localizedApiMessage(error);
  if (localized) return new Error(localized, { cause: error });
  if (error.code === "export_marker_required")
    return new Error("部分已保存的图片条目缺少标记位置或框内/框外类型，无法导出。请回到工作台补齐并点击“保存修改”后重试；未保存修改不会进入导出。", { cause: error });
  if (error.code === "export_original_unavailable")
    return new Error("部分项目文件不可用，无法生成 ZIP。请检查原稿图片和原始文本，重新上传或更换不可用的文件后重试。", { cause: error });
  const message: Record<number, string> = {
    400: "导出参数不正确，请重新选择格式和译文后重试。",
    401: "登录状态已失效，请重新登录后再创建导出。",
    403: "当前账号没有导出权限，请联系团队管理员。",
    404: "当前项目已不存在或无法访问，请返回项目列表确认。",
    409: "项目内容或导出请求状态已变化，请刷新项目、检查页面内容后重新创建导出。",
    429: "创建导出的请求过于频繁，请稍候再试。",
    500: "创建导出时发生服务错误，请稍后重试；持续失败请联系管理员。",
    503: "导出服务暂不可用，请稍后重试；持续失败请联系管理员。",
  };
  return new Error(message[error.status] || "创建导出未完成，请稍后重试；持续失败请联系管理员。", { cause: error });
}
