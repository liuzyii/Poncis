export interface User {
  id: string;
  name: string;
  email: string;
  admin: boolean;
  disabled: boolean;
  is_placeholder: boolean;
}
export interface Team {
  id: string;
  name: string;
  description: string;
  version: number;
}
export interface ScopeAccess {
  permissions: string[];
  management_level: number;
  membership: Membership | null;
}
export interface MemberProfile {
  id: string;
  name: string;
  email: string;
  disabled: boolean;
  is_placeholder: boolean;
}
export interface ProjectContributor {
  user_id: string;
  name: string;
  email: string;
  disabled: boolean;
  is_placeholder: boolean;
  last_edited_at: string;
  role_name: string;
  team_active: boolean;
  membership: Membership | null;
}
export type SettingsPanel = "account" | "team" | "requests";
export interface Project {
  id: string;
  team_id: string;
  project_set_id?: string;
  term_enabled?: boolean | null;
  name: string;
  description: string;
  source_language: string;
  tags: string[];
  status: string;
  created_at: string;
  version: number;
}
export interface Target {
  id: string;
  project_id: string;
  language_code: string;
  description: string;
  version: number;
}
export interface RecentProject extends Project {
  project_set_name: string;
  last_edited_at: string;
}
export interface ProjectDetail {
  project: Project;
  project_set?: ProjectSet;
  targets: Target[];
  permissions: string[];
}
export interface ProjectStatistics {
  page_count: number;
  source_count: number;
  translated_count: number;
  selected_count: number;
  source_characters: number;
  translation_characters: number;
  storage_bytes: number;
  unmeasured_assets: number;
}
export interface ProjectSet {
  id: string; team_id: string; name: string; description: string; source_language: string; target_language: string;
  version: number;
}
export interface TermBase {
  id: string; project_set_id: string;
  source_language: string; target_language: string; edit_time: string; version: number;
}
export interface Term {
  id: string; term_base_id: string; source: string; target: string; tip: string; origin: number;
  last_editor_name: string; edit_time: string; created_at: string; version: number;
}
export interface TermHistory {
  id: string;
  term_id: string;
  source: string;
  target: string;
  tip: string;
  editor_name: string;
  term_version: number;
  recorded_at: string;
}
export type TermMatch = Term;
export interface TermContext { enabled: boolean; bases: TermBase[]; terms: TermMatch[] }
export interface TermConflict { source: string; existing: string; proposed: string }
export interface ProposedTerm { source: string; target: string; tip: string }
export interface TermExtractionResult {
  base_id: string; proposals: ProposedTerm[]; added?: { count: number; terms: Term[] };
  existed: number; filtered: number; cached: boolean; conflicts: TermConflict[];
}
export interface ProjectFile {
  id: string;
  project_id: string;
  parent_id: string | null;
  name: string;
  display_name: string;
  kind: "folder" | "image" | "text" | "attachment";
  order_key: number;
  active_version_id: string | null;
  archived: boolean;
  version: number;
}
export interface FileVersion {
  id: string;
  file_id: string;
  version_no: number;
  previous_version_id: string | null;
  asset_id: string | null;
  source_set_version: number;
  no_text: boolean;
  created_at: string | null;
}
export interface Source {
  id: string;
  file_version_id: string;
  order_key: number;
  content: string;
  x: number | null;
  y: number | null;
  position_type: "inside" | "outside" | null;
  line_break_after: boolean | null;
  requirement: "required" | "separator" | "ignored";
  archived: boolean;
  text_version: number;
  version: number;
}
export interface FileDetail {
  file: ProjectFile;
  versions: FileVersion[];
  sources: Source[];
}
export interface Translation {
  id: string;
  source_id: string;
  target_id: string;
  contributor_id: string;
  content: string;
  selected: boolean;
  source_text_version: number;
  version: number;
  updated_at: string | null;
}
export interface TranslationHistory {
  id: string;
  translation_id: string;
  content: string;
  selected: boolean | null;
  translation_version: number | null;
  editor_name: string;
  recorded_at: string;
  occurred_at: string | null;
}
export interface SourceHistory {
  id: string;
  source_id: string;
  content: string;
  x: number | null;
  y: number | null;
  source_version: number | null;
  editor_name: string;
  recorded_at: string;
}
export interface Comment {
  id: string;
  source_id: string;
  target_id: string | null;
  user_id: string | null;
  content: string;
  version: number;
  created_at: string;
}
export interface Progress {
  required_count: number;
  translated_count: number;
  selected_count: number;
  pending_recognition_count?: number;
}
export interface Asset {
  id: string;
  status: string;
  access_state: string;
  name: string;
  display_name: string;
  purpose: string;
  size_bytes: number | null;
}
export interface SignedURL {
  url: string;
  expires_at: string;
}
export interface Role {
  id: string;
  name: string;
  permissions: string[];
  management_level: number;
  template_code: string | null;
  version: number;
}
export interface Membership {
  id: string;
  user_id: string;
  role_id: string;
  active: boolean;
  version: number;
  team_id: string | null;
  project_id: string | null;
}
export interface JoinSettings {
  id: string | null;
  team_id: string;
  policy: "closed" | "approval";
  version: number;
}
export interface JoinInfo {
  id: string;
  kind: "team";
  name: string;
  policy: "closed" | "approval";
}
export interface MembershipRequest {
  id: string;
  kind: "invitation" | "application";
  team_id: string;
  user_id: string;
  created_by: string;
  role_id: string | null;
  status: "pending" | "accepted" | "rejected" | "withdrawn";
  version: number;
  created_at: string;
  expires_at: string;
  decided_by: string | null;
  decided_at: string | null;
  user_name: string;
  creator_name: string;
  scope_name: string;
  role_name: string | null;
}
export type TaskStatus =
  | "queued"
  | "pending"
  | "running"
  | "succeeded"
  | "awaiting_save"
  | "failed"
  | "cancelled";
export interface Task {
  id: string;
  status: TaskStatus;
  filled_count?: number;
  skipped_count?: number;
  artifact_asset_id?: string | null;
  error: string | null;
  project_id: string;
  file_id?: string;
  page_name?: string;
  target_id?: string;
  file_version_id?: string;
  source_set_version?: number;
  result?: ModelResult | null;
  captured_sources?: Source[];
  applied_items?: Record<string,string>;
  captured_translations?: Record<string,{id:string;version:number;content:string;selected:boolean}|null>;
}
export interface ModelItem {
  item_key: string; source_id?: string; content?: string; x?: number; y?: number;
  position_type?: "inside" | "outside"; translation: string;
}
export interface ModelResult { items: ModelItem[] }
export interface ExportDetail {
  task: Task;
  warnings: { source_id: string; kind: string }[];
  file_count: number;
}
export interface ExportListItem {
  id: string;
  project_id: string;
  project_name: string;
  project_set_name: string;
  created_by: string;
  created_by_name: string;
  created_at: string;
  mode: "draft" | "selected_only";
  format: "zip" | "labelplus";
  status: "queued" | "running" | "succeeded" | "failed" | "cancelled";
  error: string | null;
  artifact_asset_id: string | null;
  artifact_name: string | null;
  size_bytes: number | null;
  available: boolean;
}
export interface TrackedTask {
  id: string;
  kind: "prefill" | "export" | "analysis";
  title: string;
  projectId: string;
  fileId?: string;
  targetId?: string;
  batchId?: string;
  batchOrder?: number;
}
export type PageAnalysisMode = "both" | "text" | "markers";
export interface AnalysisTask extends Task {
  file_id: string;
  file_version_id: string;
  arguments: {
    file_version_id: string;
    source_set_version: number;
    mode: PageAnalysisMode;
    overwrite: boolean;
  };
}

export interface TextCheckLine {
  source_id: string;
  source_text_version: number;
  source: string;
  translation_id: string;
  translation_version: number;
  translation_source_text_version: number;
  target: string;
  checked_source?: string;
  checked_target?: string;
}
export interface TextCheckFinding {
  source_id: string;
  kind: "term" | "typo";
  before: string;
  after: string;
  reason: string;
  replacement: string;
}
export interface TextCheckReport {
  file_id: string;
  file_version_id: string;
  target_id: string;
  term_base_id: string;
  term_base_version: number;
  lines: TextCheckLine[];
  findings: TextCheckFinding[];
  skipped: { missing: number; blank: number; stale: number };
  filtered: number;
  glossary_truncated: boolean;
}
