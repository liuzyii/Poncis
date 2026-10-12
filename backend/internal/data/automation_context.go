package data

import (
	"context"
	"encoding/json"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	entmodel "poncis/backend/internal/data/ent"
	"poncis/backend/internal/data/ent/projectdetail"
	"poncis/backend/internal/data/ent/targetdetail"
	"poncis/backend/internal/data/ent/term"
	"poncis/backend/internal/data/ent/termbasedetail"
	"poncis/backend/internal/data/postgres"
)

// LanguagePair locks the real chapter and target and reports the language pair they define.
func (w *automationWriter) LanguagePair(ctx context.Context, projectID int64, targetID int64) (automation.LanguagePair, error) {
	if err := w.requireWritableProject(ctx, projectID); err != nil {
		return automation.LanguagePair{}, err
	}
	client := postgres.ORM(w.tx)
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldID, projectdetail.FieldProjectSetID, projectdetail.FieldSourceLanguage).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.LanguagePair{}, err
	}
	targetRow, err := client.TargetDetail.Query().
		Where(targetdetail.IDEQ(targetID), targetdetail.ProjectIDEQ(projectID)).
		Select(targetdetail.FieldLanguageCode).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.LanguagePair{}, err
	}
	return automation.LanguagePair{
		ProjectID:    projectID,
		ProjectSetID: chapter.ProjectSetID,
		Source:       chapter.SourceLanguage,
		Target:       targetRow.LanguageCode,
	}, nil
}

// Pages retains visible-ancestor filtering, then orders readable pages globally like the overview.
// One extra row detects an oversized batch instead of silently discarding its tail.
func (w *automationWriter) Pages(ctx context.Context, projectID int64, scope *int64) ([]editing.File, error) {
	rows, err := w.tx.Query(ctx, `WITH RECURSIVE visible AS (
 SELECT f.* FROM files f WHERE f.project_id=$1 AND NOT f.archived AND f.parent_id IS NULL
 UNION ALL
 SELECT f.* FROM files f JOIN visible parent ON f.parent_id=parent.id
 WHERE f.project_id=$1 AND NOT f.archived
)
SELECT id,project_id,name,display_name,kind,parent_id,active_version_id,order_key,version,archived
FROM visible
WHERE kind IN('image','text') AND active_version_id IS NOT NULL
 AND ($2::bigint IS NULL OR id=$2::bigint)
ORDER BY order_key,id LIMIT 5001`, projectID, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []editing.File{}
	for rows.Next() {
		var row entmodel.File
		if err := rows.Scan(&row.ID, &row.ProjectID, &row.Name, &row.DisplayName, &row.Kind, &row.ParentID, &row.ActiveVersionID, &row.OrderKey, &row.Version, &row.Archived); err != nil {
			return nil, err
		}
		values = append(values, fileValue(&row))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(values) > 5000 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Project has more than 5000 pages"}
	}
	return values, nil
}

// LiveSources lists every readable line of one page. The callers filter the ignored requirement
// themselves, because the same list decides whether a page is an initial page before any filtering.
func (w *automationWriter) LiveSources(ctx context.Context, versionID int64) ([]editing.Source, error) {
	return readVersionSources(ctx, w.tx, versionID, false)
}

// CaptureContext freezes the chapter prose, the target description, the current and adjacent pages,
// and the thin terminology snapshot. Every statement reads at the transaction's own isolation, which
// the caller keeps open around them; the budgets stay in the business layer.
func (w *automationWriter) CaptureContext(ctx context.Context, projectID int64, targetID int64, fileID int64) (automation.TranslationContext, []automation.TermReference, error) {
	value := automation.TranslationContext{Version: 1, AdjacentPages: []automation.PageContext{}}
	client := postgres.ORM(w.tx)
	chapter, err := client.ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(
			projectdetail.FieldName, projectdetail.FieldDescription, projectdetail.FieldSourceTitle,
			projectdetail.FieldTargetTitle, projectdetail.FieldTags, projectdetail.FieldProjectSetID,
		).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	value.Project.Name = chapter.Name
	value.Project.Description = chapter.Description
	// The view leaves both titles nullable; a frozen context keeps them as empty strings.
	if chapter.SourceTitle != nil {
		value.Project.SourceTitle = *chapter.SourceTitle
	}
	if chapter.TargetTitle != nil {
		value.Project.TargetTitle = *chapter.TargetTitle
	}
	value.Project.Tags = chapter.Tags
	if value.Project.Tags == nil {
		value.Project.Tags = []string{}
	}
	targetRow, err := client.TargetDetail.Query().
		Where(targetdetail.IDEQ(targetID), targetdetail.ProjectIDEQ(projectID)).
		Select(targetdetail.FieldDescription).
		ForShare().
		Only(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	value.TargetDescription = targetRow.Description
	// Narrative order follows the overview's visible pages, read together at one snapshot.
	var raw json.RawMessage
	err = w.tx.QueryRow(ctx, `
WITH RECURSIVE tree AS (
 SELECT f.*,f.name AS path FROM files f WHERE f.project_id=$1 AND NOT f.archived AND f.parent_id IS NULL
 UNION ALL
 SELECT f.*,p.path||'/'||f.name FROM files f JOIN tree p ON f.parent_id=p.id
 WHERE f.project_id=$1 AND NOT f.archived
), pages AS (
 SELECT *,row_number() OVER(ORDER BY order_key,id) AS seq FROM tree
 WHERE kind IN('image','text') AND active_version_id IS NOT NULL
), current AS (
 SELECT seq FROM pages WHERE id=$2
), nearby AS (
 SELECT p.*,CASE WHEN p.id=$2 THEN 'current' WHEN p.seq<c.seq THEN 'previous' ELSE 'next' END AS relation
 FROM pages p CROSS JOIN current c WHERE abs(p.seq-c.seq)<=1
)
SELECT COALESCE(jsonb_agg(jsonb_build_object(
 'file_id',p.id::text,'file_version_id',p.active_version_id::text,'path',p.path,'relation',p.relation,
 'sources',(
  SELECT COALESCE(jsonb_agg(line ORDER BY order_key,id),'[]'::jsonb) FROM (
   SELECT s.order_key,s.id,jsonb_build_object(
    'source_id',s.id::text,
    'content',left(s.content,2048),
    'translation',left(COALESCE(t.content,''),4096),
    'translation_stale',COALESCE(t.source_text_version<>s.text_version,false),
    'selected',COALESCE(t.selected AND t.source_text_version=s.text_version,false),
    'x',s.x,'y',s.y,'position_type',s.position_type,'requirement',s.requirement,
    'truncated',length(s.content)>2048 OR length(COALESCE(t.content,''))>4096
   ) AS line
   FROM sources s
   LEFT JOIN translations t ON t.source_id=s.id AND t.target_id=$3 AND t.content<>''
   WHERE s.file_version_id=p.active_version_id AND NOT s.archived AND s.requirement<>'ignored'
   ORDER BY s.order_key,s.id LIMIT CASE WHEN p.id=$2 THEN 3001 ELSE 201 END
  ) lines
 )
) ORDER BY p.seq),'[]'::jsonb)
FROM nearby p`, projectID, fileID, targetID).Scan(&raw)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	pages := []automation.PageContext{}
	if err = json.Unmarshal(raw, &pages); err != nil {
		return automation.TranslationContext{}, nil, err
	}
	for _, page := range pages {
		if page.Relation == "current" {
			value.CurrentPage = page
			continue
		}
		value.AdjacentPages = append(value.AdjacentPages, page)
	}
	// The glossary is a thin projection of the work's own bank.
	base, err := client.TermBaseDetail.Query().
		Where(termbasedetail.ProjectSetIDEQ(chapter.ProjectSetID)).
		Select(termbasedetail.FieldID).
		Only(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	terms, err := client.Term.Query().
		Where(term.TermBaseIDEQ(base.ID)).
		Order(term.BySource()).
		All(ctx)
	if err != nil {
		return automation.TranslationContext{}, nil, err
	}
	references := make([]automation.TermReference, 0, len(terms))
	for _, row := range terms {
		references = append(references, automation.TermReference{ID: row.ID, Source: row.Source, Target: row.Target, Tip: row.Tip, Version: row.Version})
	}
	return value, references, nil
}

// SourceLanguage captures the work's own configured original language for page analysis.
func (w *automationWriter) SourceLanguage(ctx context.Context, projectID int64) (string, error) {
	if err := w.requireWritableProject(ctx, projectID); err != nil {
		return "", err
	}
	row, err := postgres.ORM(w.tx).ProjectDetail.Query().
		Where(projectdetail.IDEQ(projectID)).
		Select(projectdetail.FieldSourceLanguage).
		ForShare().
		Only(ctx)
	if err != nil {
		return "", err
	}
	return row.SourceLanguage, nil
}

func (w *automationWriter) requireWritableProject(ctx context.Context, projectID int64) error {
	archived, err := w.lockProject(ctx, projectID)
	if err != nil {
		return err
	}
	if archived {
		return &biz.Error{Code: biz.CodeConflict, Message: "Project is archived"}
	}
	return nil
}
