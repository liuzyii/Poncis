export interface TextLine {
  content: string;
  order_key: number;
  requirement: "required" | "separator";
}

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
  return lines.map((content, order_key) => ({
    content,
    order_key,
    requirement: content.trim() ? "required" : "separator",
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
