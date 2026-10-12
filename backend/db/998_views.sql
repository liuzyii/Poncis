-- Views and standalone sequences. The detail entities are views over the tables.
SET search_path = app, public;
CREATE OR REPLACE VIEW app.membership_request_details AS  SELECT r.id,
    r.kind,
    r.team_id,
    r.user_id,
    r.created_by,
    r.role_id,
    r.status,
    r.version,
    r.created_at,
    r.expires_at,
    r.decided_by,
    r.decided_at,
    u.name AS user_name,
    COALESCE(NULLIF(r.creator_name_snapshot, ''), c.name) AS creator_name,
    t.name AS scope_name,
    ro.name AS role_name
   FROM membership_requests r
     JOIN users u ON u.id = r.user_id
     JOIN users c ON c.id = r.created_by
     JOIN teams t ON t.id = r.team_id
     LEFT JOIN roles ro ON ro.id = r.role_id;
CREATE OR REPLACE VIEW app.project_details AS  SELECT p.id,
    p.name,
    p.description,
    p.source_title,
    p.target_title,
    p.status,
    p.version,
    p.project_set_id,
    p.term_extract_token,
    p.term_extract_started_at,
    p.last_term_extract_hash,
    p.last_term_extract_result,
    p.created_at,
    s.team_id,
    s.source_language,
    s.name AS collection_label,
    COALESCE(( SELECT array_agg(project_tags.tag ORDER BY project_tags.tag) AS array_agg
           FROM project_tags
          WHERE project_tags.project_id = p.id), '{}'::text[]) AS tags
   FROM projects p
     JOIN project_sets s ON s.id = p.project_set_id;
CREATE OR REPLACE VIEW app.role_details AS  SELECT id,
    scope,
    team_id,
    project_id,
    template_code,
    name,
    management_level,
    version,
    COALESCE(( SELECT array_agg(role_permissions.permission ORDER BY role_permissions.permission) AS array_agg
           FROM role_permissions
          WHERE role_permissions.role_id = r.id), '{}'::text[]) AS permissions
   FROM roles r;
CREATE OR REPLACE VIEW app.target_details AS  SELECT t.id,
    t.project_id,
    t.description,
    t.version,
    s.target_language AS language_code
   FROM targets t
     JOIN projects p ON p.id = t.project_id
     JOIN project_sets s ON s.id = p.project_set_id;
CREATE OR REPLACE VIEW app.term_base_details AS  SELECT b.id,
    b.project_set_id,
    s.source_language,
    s.target_language,
    b.edit_time,
    b.version
   FROM term_bases b
     JOIN project_sets s ON s.id = b.project_set_id;
