export interface TextLine {
  content: string;
  order: number;
}

export type SourceRequirement = "required" | "separator";

/**
 * requirement is no longer stored by the source DTO: a text page's blank line is a separator,
 * while every image entry (even one without recognized text) still expects a translation.
 * Whitespace matches Go's unicode.IsSpace exactly; FEFF is not whitespace.
 */
const goWhitespace = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/g;

export const sourceRequirement = (raw: string, kind?: string): SourceRequirement =>
  kind === "text" && !raw.replace(goWhitespace, "") ? "separator" : "required";

export const maxContentCharacters = 1000;

/** Count Unicode code points without changing spaces or line endings. */
export const textCharacterCount = (content: string) => Array.from(content).length;

export function contentLengthError(content: string, label = "正文"): string | undefined {
  const count = textCharacterCount(content);
  if (count > maxContentCharacters)
    return `${label}最多允许 ${maxContentCharacters.toLocaleString("zh-CN")} 个字符，当前有 ${count.toLocaleString("zh-CN")} 个。请缩短正文后重试。`;
}

export function validateContentLength(content: string, label = "正文") {
  const error = contentLengthError(content, label);
  if (error) throw new Error(error);
}

// Keep each original line ending in its content, without a phantom trailing row.
export function splitText(text: string): TextLine[] {
  const lines = text.match(/[^\r\n]*(?:\r\n|\r|\n)|[^\r\n]+$/g) || [];
  return lines.map((content, index) => ({
    content,
    order: index + 1,
  }));
}

export async function readTextLines(file: File): Promise<TextLine[]> {
  let text: string;
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(
      await file.arrayBuffer(),
    );
  } catch {
    throw new Error("文本原稿须使用 UTF-8 编码。请转换编码后重新上传。");
  }
  const lines = splitText(text);
  lines.forEach((line, index) => validateContentLength(line.content, `第 ${index + 1} 行原文`));
  return lines;
}
