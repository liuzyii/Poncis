package data

import (
	"context"
	"poncis/backend/internal/biz/project"
	"poncis/backend/internal/data/postgres"
)

// Statistics aggregates a single database snapshot. Sources and drafts belong
// to active page versions; retained upload assets are counted once, separately
// from generated exports and incomplete uploads.
func (r *ProjectRepository) Statistics(ctx context.Context, projectID int64) (project.Statistics, error) {
	value, err := postgres.One[project.Statistics](ctx, r.db, `WITH RECURSIVE visible_tree AS (
 SELECT id,kind,active_version_id FROM files
 WHERE project_id=$1 AND parent_id IS NULL AND NOT archived
 UNION ALL
 SELECT f.id,f.kind,f.active_version_id FROM files f JOIN visible_tree p ON f.parent_id=p.id
 WHERE f.project_id=$1 AND NOT f.archived
), visible_files AS (
 SELECT * FROM visible_tree WHERE kind<>'folder'
), current_sources AS (
 SELECT s.id,s.content,s.text_version FROM sources s
 JOIN visible_files f ON f.active_version_id=s.file_version_id
 WHERE NOT s.archived AND s.requirement='required'
), current_translations AS (
 SELECT t.content,t.selected,t.source_text_version,s.text_version
 FROM translations t JOIN current_sources s ON s.id=t.source_id
 WHERE t.target_id=(SELECT min(id) FROM targets WHERE project_id=$1)
), stored_assets AS (
 SELECT a.size_bytes FROM assets a
 WHERE a.project_id=$1 AND a.purpose<>'export' AND a.status NOT IN('registered','pending')
 AND EXISTS(SELECT 1 FROM file_versions v JOIN files f ON f.id=v.file_id WHERE f.project_id=$1 AND v.asset_id=a.id)
)
SELECT
 (SELECT count(*) FROM visible_files WHERE kind IN('image','text')) AS page_count,
 (SELECT count(*) FROM current_sources) AS source_count,
 (SELECT count(*) FROM current_translations WHERE content<>'') AS translated_count,
 (SELECT count(*) FROM current_translations WHERE selected AND source_text_version=text_version) AS selected_count,
 (SELECT COALESCE(sum(length(regexp_replace(content,U&'[[:space:]\0085\00A0\1680\2000-\200A\2028\2029\202F\205F\3000]','','g'))),0)::bigint FROM current_sources) AS source_characters,
 (SELECT COALESCE(sum(length(regexp_replace(content,U&'[[:space:]\0085\00A0\1680\2000-\200A\2028\2029\202F\205F\3000]','','g'))),0)::bigint FROM current_translations) AS translation_characters,
 (SELECT COALESCE(sum(size_bytes),0)::bigint FROM stored_assets) AS storage_bytes,
 (SELECT count(*) FROM stored_assets WHERE size_bytes IS NULL) AS unmeasured_assets
FROM projects WHERE id=$1`, projectID)
	return value, storageError(err)
}
