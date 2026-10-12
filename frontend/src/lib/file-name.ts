import type { ProjectFile } from "./types";

type NamedFile = Pick<ProjectFile, "name" | "kind">;

/** The suffix is storage metadata, not part of the editable page title. */
export function fileNameExtension(file: NamedFile): string {
  if (file.kind === "folder") return "";
  const dot = file.name.lastIndexOf(".");
  const suffix = file.name.slice(dot);
  return dot > 0 && /^\.[a-z\d]{1,10}$/i.test(suffix) ? suffix : "";
}

export function fileDisplayName(file: NamedFile): string {
  const suffix = fileNameExtension(file);
  return suffix ? file.name.slice(0, -suffix.length) : file.name;
}

export function withFileDisplayName(file: NamedFile, name: string): string {
  return name + fileNameExtension(file);
}
