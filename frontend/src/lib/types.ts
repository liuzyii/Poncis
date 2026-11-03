import type { TaskTimestamps } from "./task-types";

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
  join_policy: "closed" | "approval" | "open";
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
  name: string;
  description: string;
  source_language: string;
  status: string;
  created_at: string;
  version: number;
}
export interface RecentProject extends Project {
  project_set_name: string;
  last_edited_at: string;
}
export interface ProjectDetail {
  project: Project;
  project_set?: ProjectSet;
  permissions: string[];
}
export interface ProjectStatistics {
  page_count: number;
  source_count: number;
  translated_count: number;
  proofread_count: number;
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
  source_language: string; target_language: string; version: number;
}
export interface Term {
  id: string; term_base_id: string; source: string; target: string; tip: string; type: number; source_project_name: string;
  created_by: string | null; creator_name: string; created_at: string;
}
export type TermMatch = Term;
export interface TermContext { base: TermBase; terms: TermMatch[] }
export interface TermConflict { source: string; existing: string; proposed: string; unconfirmed?: boolean }
export interface ProposedTerm { source: string; target: string; tip: string; type: number }
export interface TermExtractionResult {
  base_id: string; proposals: ProposedTerm[]; added?: { count: number; terms: Term[] };
  existed: number; filtered: number; conflicts: TermConflict[];
}
export interface Page {
  id: string;
  project_id: string;
  name: string;
  display_name: string;
  kind: "image" | "text";
  order_key: number;
  asset_id: string | null;
}
export interface Source {
  id: string;
  page_id: string;
  order: number;
  raw: string;
  x: number | null;
  y: number | null;
  position_type: "inside" | "outside" | null;
  translation?: Translation;
  proof?: Proof | null;
}
export interface PageDetail {
  page: Page;
  sources: Source[];
}
export interface Translation {
  id: string;
  source_id: string;
  content: string;
  created_by: string | null;
  creator_name: string;
  created_at: string | null;
}
export interface Proof {
  id: string;
  source_id: string;
  content: string;
  created_by: string | null;
  creator_name: string;
  created_at: string | null;
}
export interface Comment {
  id: string;
  source_id: string;
  user_id: string | null;
  content: string;
  version: number;
  created_at: string;
}
export interface Progress {
  required_count: number;
  translated_count: number;
  proofread_count: number;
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
export interface JoinInfo {
  id: string;
  kind: "team";
  name: string;
  policy: "closed" | "approval" | "open";
}
export interface JoinResult {
  joined: boolean;
  request?: MembershipRequest;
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
  decided_at: string | null;
  user_name: string;
  creator_name: string;
  scope_name: string;
  role_name: string | null;
}
export type TaskStatus = import("./task-types").TaskState;
export interface Task extends TaskTimestamps {
  id: string;
  retry_count?: number;
  storage_bytes?: number;
  status: TaskStatus;
  artifact_asset_id?: string | null;
  project_id: string;
  format?: "zip" | "labelplus";
  page_id?: string;
  result?: ModelResult | null;
  captured_sources?: Source[];
  captured_asset_id?: string;
  captured_translations?: Record<string,{id:string;content:string}|null>;
}
export interface ModelItem {
  item_key: string; source_id?: string; content?: string; order?: number; x?: number; y?: number;
  position_type?: "inside" | "outside"; translation: string;
}
export interface ModelResult { items: ModelItem[] }
export interface ExportListItem extends TaskTimestamps {
  storage_bytes?: number;
  retry_count?: number;
  id: string;
  project_id: string;
  project_name: string;
  project_set_name: string;
  created_by: string;
  created_by_name: string;
  mode: "draft" | "proofread_only";
  format: "zip" | "labelplus";
  status: "queued" | "running" | "succeeded" | "failed" | "cancelled";
  artifact_asset_id: string | null;
  artifact_name: string | null;
  size_bytes: number | null;
  available: boolean;
}
export interface AnalysisBatchReceipt {
  task_ids: string[];
}
export interface AnalysisTask extends Task {
  page_id: string;
}

export type TextCheckField = "translation" | "proof";
export interface TextCheckLine {
  source_id: string;
  source: string;
  field: TextCheckField;
  record_id: string;
  target: string;
  checked_source?: string;
  checked_target?: string;
}
export interface TextCheckFinding {
  source_id: string;
  field: TextCheckField;
  kind: "term" | "typo";
  before: string;
  after: string;
  reason: string;
  replacement: string;
}
export interface TextCheckReport {
  page_id: string;
  term_base_id: string;
  term_base_version: number;
  lines: TextCheckLine[];
  findings: TextCheckFinding[];
  skipped: { missing: number; blank: number; stale: number };
  filtered: number;
  glossary_truncated: boolean;
}
