import { textCharacterCount } from "./text";

const byteLength = (value: string) => new TextEncoder().encode(value).length;

export function characterLimitError(value: string, maximum: number, label = "内容"): string | undefined {
  if (textCharacterCount(value) > maximum) return `${label}最多 ${maximum.toLocaleString("zh-CN")} 个字符。`;
}

export function nameError(value: string): string | undefined {
  if (!value.trim()) return "请输入显示名称。";
  return characterLimitError(value.trim(), 100, "显示名称");
}

export function emailError(value: string): string | undefined {
  const email = value.trim();
  if (!email) return "请输入邮箱。";
  if (email !== value) return "请去掉邮箱地址前后的空格。";
  const parts = email.split("@");
  if (byteLength(email) > 254 || parts.length !== 2) return "请输入有效的邮箱地址。";
  const [local, domain] = parts;
  if (!/^[a-z0-9.!#$%&'*+/=?^_`{|}~-]+$/i.test(local) || local.startsWith(".") || local.endsWith(".") || local.includes("..") ||
    !domain.split(".").every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))) {
    return "请输入有效的邮箱地址。";
  }
}

// Existing credentials keep their original policy. Never trim a password or
// apply the new-password minimum to a login/current-password field.
export function currentPasswordError(value: string): string | undefined {
  if (!value) return "请输入密码。";
  if (byteLength(value) > 1024) return "密码过长，请检查输入。";
}

export function newPasswordError(value: string): string | undefined {
  if (!value) return "请输入密码。";
  if (/[^\x21-\x7e]/.test(value)) return "密码只允许英文字母、数字和常见半角符号，不含空格。";
  if (value.length < 6 || value.length > 16) return "密码长度应为 6 到 16 个字符。";
}

export function confirmPasswordError(value: string, password: string): string | undefined {
  if (!value) return "请再输入一次新密码。";
  if (value !== password) return "两次输入的新密码不一致。";
}
