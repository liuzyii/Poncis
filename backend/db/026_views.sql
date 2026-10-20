-- Detail views derive ownership and presentation facts from their single source.
SET search_path = app, public;
CREATE VIEW app.source_detail AS
 SELECT s.*, p.project_id,
   CASE WHEN p.kind = 'text'
     AND regexp_replace(s.raw, U&'[\0009-\000D\0020\0085\00A0\1680\2000-\200A\2028\2029\202F\205F\3000]', '', 'g') = ''
     THEN 'separator' ELSE 'required' END AS requirement
 FROM app.source s JOIN app.page p ON p.id = s.page_id;
CREATE VIEW app.comment_detail AS
 SELECT c.*, p.project_id
 FROM app.comment c
 JOIN app.source s ON s.id = c.source_id
 JOIN app.page p ON p.id = s.page_id;
-- Select first, then test content. Empty saved text remains the current value.
CREATE VIEW app.current_translation AS
 SELECT DISTINCT ON (t.source_id) t.*, p.project_id
 FROM app.translation t
 JOIN app.source s ON s.id = t.source_id
 JOIN app.page p ON p.id = s.page_id
 ORDER BY t.source_id, t.id DESC;
CREATE VIEW app.current_proof AS
 SELECT DISTINCT ON (r.source_id) r.*, p.project_id
 FROM app.proof r
 JOIN app.source s ON s.id = r.source_id
 JOIN app.page p ON p.id = s.page_id
 ORDER BY r.source_id, r.id DESC;
CREATE VIEW app.current_term AS
 SELECT DISTINCT ON (term_base_id, source) * FROM app.term
 ORDER BY term_base_id, source, id DESC;
CREATE VIEW app.membership_request_detail AS
 SELECT r.*, u.name AS user_name, c.name AS creator_name,
   t.name AS scope_name, ro.name AS role_name
 FROM app.membership_request r
 JOIN app.usr u ON u.id = r.user_id
 JOIN app.usr c ON c.id = r.created_by
 JOIN app.team t ON t.id = r.team_id
 LEFT JOIN app.role ro ON ro.id = r.role_id;
CREATE VIEW app.project_detail AS
 SELECT p.*, s.team_id, s.source_language, s.target_language,
   s.name AS collection_label
 FROM app.project p JOIN app.project_set s ON s.id = p.project_set_id;
CREATE VIEW app.role_detail AS
 SELECT r.*, CASE WHEN team_id IS NOT NULL THEN 'team' ELSE 'project' END AS scope,
   COALESCE((SELECT array_agg(permission ORDER BY permission)
     FROM app.role_permission WHERE role_id = r.id), '{}'::text[]) AS permissions
 FROM app.role r;
CREATE VIEW app.term_base_detail AS
 SELECT b.*, s.source_language, s.target_language
 FROM app.term_base b JOIN app.project_set s ON s.id = b.project_set_id;
