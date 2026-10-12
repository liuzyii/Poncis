import { ApiError } from "./api";

/** Keep export admission failures actionable without replacing a specific server explanation. */
export function exportCreationError(error: unknown): unknown {
  if (!(error instanceof ApiError)) {
    return error instanceof TypeError ? new Error("未能收到创建导出的响应，请检查网络后重试。", { cause: error }) : error;
  }
  const generic = ["请求未完成，请稍后重试。", "操作与当前状态冲突，请刷新后重新确认。"];
  if (/[\u3400-\u9fff]/.test(error.message) && !generic.includes(error.message)) return new Error(error.message, { cause: error });
  if (error.message === "Image source requires marker coordinates and position type")
    return new Error("部分已保存的图片条目缺少标记位置或框内/框外类型，无法导出。请回到工作台补齐并点击“保存修改”后重试；未保存修改不会进入导出。", { cause: error });
  if (error.message === "ZIP original image asset is unavailable")
    return new Error("部分页面的原稿图片不可用，无法生成 ZIP。请在项目文件设置中更换图片后重试，或选择 txt（LabelPlus）导出。", { cause: error });
  if (error.status === 409 && /idempotency|key.*(used|different)|different.*key/i.test(error.message))
    return new Error("本次导出请求标识已用于另一组参数，请刷新页面后重新创建导出。", { cause: error });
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

/** Stored worker failure codes identify the failed step, not an unverified root cause. */
export function exportFailureMessage(code: string): string {
  return ({
    storage_failed: "读取项目原稿失败，请检查页面图片能否正常打开后重新导出。",
    build_failed: "导出文件生成失败，请重新创建导出；再次失败请联系管理员。",
    upload_failed: "导出文件上传失败，请稍后重新创建导出；持续失败请联系管理员检查存储服务。",
    object_conflict: "导出文件保存时发生存储冲突，请重新创建导出；再次失败请联系管理员。",
    commit_failed: "导出文件未能保存，请重新创建导出；持续失败请联系管理员。",
    image_unavailable: "原稿图片不可用，请检查项目页面或更换图片后重新导出。",
  } as Record<string,string>)[code] || "导出失败，请重新创建导出；再次失败请联系管理员。";
}
