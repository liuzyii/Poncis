export interface TextLine {
  content: string;
  order_key: number;
  requirement: "required" | "separator";
  line_break_after: boolean;
}

// Preserve blank lines and the final newline without adding a phantom trailing row.
export function splitText(text: string): TextLine[] {
  if (!text) return [];
  const lines = text.replace(/\r\n?/g, "\n").split("\n");
  const endsWithBreak = lines[lines.length - 1] === "";
  if (endsWithBreak) lines.pop();
  return lines.map((content, order_key) => ({
    content,
    order_key,
    requirement: content.trim() ? "required" : "separator",
    line_break_after: order_key < lines.length - 1 || endsWithBreak,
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
  if (
    lines.some((line) => new TextEncoder().encode(line.content).length > 100000)
  )
    throw new Error("有一行原文超过 100 KB，请拆成较短的行后上传。");
  return lines;
}
