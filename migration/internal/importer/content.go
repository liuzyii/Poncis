package importer

import (
	"fmt"
	"sort"
	"strings"
)

func (p *Plan) glossaries() {
	// The actual legacy snapshot has no terminology. Poncis creates empty shared
	// banks; term types are a new Poncis concept and are never inferred from legacy text.
	if len(p.data["Term"]) > 0 {
		p.issue("Term", "", "term_bank", "Unexpected legacy terms; the supported source snapshot contains no terminology", true)
	}
}
func fileKind(d Document) string {
	switch number(d["type"]) {
	case 2:
		return "image"
	case 3:
		return "text"
	default:
		return ""
	}
}

// displayName initializes the title without changing the original filename or storage path.
func displayName(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[:dot]
	}
	return name
}

// assetAvailability converts legacy workflow codes into storage-neutral facts.
// The original numeric code remains in the read-only source snapshot.
func assetAvailability(d Document) (status, access string) {
	status, access = "ready", "open"
	code := number(d["file_not_exist_reason"])
	if code != 0 {
		status = "unavailable"
	}
	if number(d["safe_status"]) == 5 || code == 4 {
		access = "blocked"
	}
	return
}

func (p *Plan) files() {
	// A legacy File becomes exactly one page. A source with a revision chain or a
	// non-page object requires an explicit conversion decision; never drop it.
	if len(p.Manifest.FileGroups) != 0 || len(p.Manifest.ActiveVersions) != 0 {
		p.issue("File", "", "manifest", "File grouping and active-version overrides are unsupported by the single-page model", true)
	}
	docs := append([]Document{}, p.data["File"]...)
	sort.Slice(docs, func(i, j int) bool {
		a, b := text(docs[i]["dir_sort_name"]), text(docs[j]["dir_sort_name"])
		if a == b {
			a, b = text(docs[i]["sort_name"]), text(docs[j]["sort_name"])
		}
		if a == b {
			return text(docs[i]["_id"]) < text(docs[j]["_id"])
		}
		return a < b
	})
	projectNames := map[string]map[string]string{}
	projectPages := map[string]int{}
	for _, d := range docs {
		id, projectID, kind := text(d["_id"]), text(d["project"]), fileKind(d)
		if kind == "" {
			p.issue("File", id, "type", "Only image and text pages are supported; folders and attachments require an explicit source decision", true)
			continue
		}
		if text(d["parent"]) != "" {
			p.issue("File", id, "parent", "A page cannot belong to a folder", true)
		}
		if text(d["old_revision"]) != "" {
			p.issue("File", id, "old_revision", "Image revision history cannot be silently reduced to a single page", true)
		}
		name := text(d["name"])
		if projectNames[projectID] == nil {
			projectNames[projectID] = map[string]string{}
		}
		if previous, exists := projectNames[projectID][name]; exists {
			p.issue("File", id, "name", "Duplicate physical filename in project: "+name+" (also "+previous+")", true)
		}
		projectNames[projectID][name] = id
		projectPages[projectID]++
		if projectPages[projectID] == 257 {
			p.issue("Project", projectID, "pages", "Project exceeds 256 pages; an explicit source grouping decision is required", true)
		}
		var asset any
		if save := text(d["save_name"]); save != "" {
			status, access := assetAvailability(d)
			asset = p.id("File", id, "asset")
			p.add("File", d, "asset", "asset", map[string]any{"project_id": p.ref("Project", projectID, "project"), "purpose": map[string]string{"image": "source_image", "text": "source_text"}[kind], "name": name, "path": p.Manifest.FilePrefix + save, "status": status, "access_state": access})
			p.metadata = append(p.metadata, metadataRow{Table: "asset_origins", Values: map[string]any{"asset_id": asset, "legacy_md5": text(d["md5"])}})
		}
		p.add("File", d, "page", "page", map[string]any{"project_id": p.ref("Project", projectID, "project"), "name": name, "display_name": displayName(name), "kind": kind, "order_key": int64(projectPages[projectID]), "asset_id": asset})
	}
}
func (p *Plan) sourceProject(d Document) string {
	file, ok := p.index["File"][text(d["file"])]
	if !ok {
		p.issue("Source", text(d["_id"]), "file", "Source file missing", true)
		return ""
	}
	return text(file["project"])
}
func (p *Plan) sources() {
	docs := append([]Document{}, p.data["Source"]...)
	sort.Slice(docs, func(i, j int) bool {
		a, b := docs[i], docs[j]
		if text(a["file"]) != text(b["file"]) {
			return text(a["file"]) < text(b["file"])
		}
		if number(a["rank"]) != number(b["rank"]) {
			return number(a["rank"]) < number(b["rank"])
		}
		return text(a["_id"]) < text(b["_id"])
	})
	ranks := map[string]bool{}
	pageOrders := map[string]int64{}
	for _, d := range docs {
		id := text(d["_id"])
		fileID := text(d["file"])
		rankKey := fileID + fmt.Sprint(number(d["rank"]))
		if ranks[rankKey] {
			p.issue("Source", id, "rank", "Duplicate rank ordered by legacy ID", false)
		}
		ranks[rankKey] = true
		file := p.index["File"][fileID]
		if fileKind(file) != "image" && fileKind(file) != "text" {
			p.issue("Source", id, "file", "Source belongs to a non-translatable file", true)
		}
		x, y := floating(d["x"]), floating(d["y"])
		if (x == nil) != (y == nil) {
			x = nil
			y = nil
		}
		if fileKind(file) == "image" && (x == nil || y == nil) {
			p.issue("Source", id, "x/y", "Marker missing or invalid; text retained", false)
		}
		var placement any
		switch number(d["position_type"]) {
		case 1:
			placement = "inside"
		case 2:
			placement = "outside"
		default:
			if fileKind(file) == "image" {
				p.issue("Source", id, "position_type", "Unknown Labelplus group", false)
			}
		}
		pageOrders[fileID]++
		p.add("Source", d, "source", "source", map[string]any{"page_id": p.ref("File", fileID, "page"), "raw": text(d["content"]), "order": pageOrders[fileID], "x": x, "y": y, "position_type": placement})
	}
	for _, d := range p.data["Tip"] {
		oldSource := text(d["source"])
		_, ok := p.index["Source"][oldSource]
		if !ok {
			p.issue("Tip", text(d["_id"]), "source", "Comment source missing", true)
			continue
		}
		fields := map[string]any{"source_id": p.ref("Source", oldSource, "source"), "content": text(d["content"]), "user_id": p.optionalUser(text(d["user"]))}
		if t := timestamp(d["create_time"]); t != nil {
			fields["created_at"] = t
		}
		p.add("Tip", d, "comment", "comment", fields)
	}
}
func (p *Plan) translations() {
	// The snapshot contains each member's current translation, not a save ledger.
	// Preserve one confirmed winner's two independent texts; never manufacture
	// separate save events from its content/proofread_content fields.
	groups, order := map[string][]Document{}, []string{}
	for _, d := range p.data["Translation"] {
		id, sourceID, targetID := text(d["_id"]), text(d["source"]), text(d["target"])
		src, ok := p.index["Source"][sourceID]
		if !ok {
			p.issue("Translation", id, "source", "Translation source missing", true)
			continue
		}
		projectID := p.sourceProject(src)
		if target, ok := p.index["Target"][targetID]; !ok || text(target["project"]) != projectID {
			p.issue("Translation", id, "target", "Translation target is outside source project", true)
		}
		if _, seen := groups[sourceID]; !seen {
			order = append(order, sourceID)
		}
		groups[sourceID] = append(groups[sourceID], d)
	}
	for _, sourceID := range order {
		candidates := groups[sourceID]
		// This preserves the established shared-current selection rule. The legacy
		// edit time also changed on selection, so it is not a body-save timestamp.
		sort.SliceStable(candidates, func(i, j int) bool {
			left, right := timestamp(candidates[i]["edit_time"]), timestamp(candidates[j]["edit_time"])
			if left == nil {
				left = timestamp(candidates[i]["create_time"])
			}
			if right == nil {
				right = timestamp(candidates[j]["create_time"])
			}
			if left != nil && right != nil && left.(int64) != right.(int64) {
				return left.(int64) > right.(int64)
			}
			if (left == nil) != (right == nil) {
				return left != nil
			}
			return text(candidates[i]["_id"]) > text(candidates[j]["_id"])
		})
		winner := candidates[0]
		winnerOld := text(winner["_id"])
		winnerID := p.id("Translation", winnerOld, "translation")
		for _, d := range candidates {
			p.ids["Translation/"+text(d["_id"])+"/translation"] = winnerID
		}
		author := text(winner["user"])
		p.add("Translation", winner, "translation", "translation", map[string]any{
			"source_id": p.ref("Source", sourceID, "source"), "content": text(winner["content"]),
			"created_by": p.knownUser(author), "creator_name": p.editorName(author), "created_at": nil,
		})
		if body := text(winner["proofread_content"]); body != "" {
			author = text(winner["proofreader"])
			p.add("Translation", winner, "proof", "proof", map[string]any{
				"source_id": p.ref("Source", sourceID, "source"), "content": body,
				"created_by": p.knownUser(author), "creator_name": p.editorName(author), "created_at": nil,
			})
		}
		// Other members' candidates are alternatives, not saves of the shared row.
		// Their complete original fields and identities remain offline evidence.
		for _, d := range candidates[1:] {
			old := text(d["_id"])
			archiveID := p.id("Translation", old, "translation_archive")
			archiveKey, archiveHash := "Translation/"+old+"/translation_archive", hashDoc(d)
			if p.existing[archiveKey] && p.hashes[archiveKey] != archiveHash {
				p.issue("Translation", old, "_id", "Imported source changed; old snapshots cannot overwrite new edits", true)
			}
			p.rows = append(p.rows, row{Model: "Translation", OldID: old, Kind: "translation_archive", Table: "translation_merge_archive", Values: map[string]any{
				"original_translation_id": archiveID, "retained_translation_id": winnerID,
				"project_id": p.ref("Project", p.sourceProject(p.index["Source"][sourceID]), "project"),
				"source_id":  p.ref("Source", sourceID, "source"), "translation_snapshot": d,
			}, MappingID: archiveID, Hash: archiveHash, Existing: p.existing[archiveKey]})
			p.Report.ImportedCounts["translation_merge_archive"]++
			p.add("Translation", d, "translation", "translation", map[string]any{})
			p.rows[len(p.rows)-1].MappingOnly = true
			p.Report.ImportedCounts["translation"]--
		}
	}
}
func (p *Plan) artifacts() {
	for _, d := range p.data["Output"] {
		if number(d["status"]) != 4 || text(d["file_name"]) == "" {
			continue
		}
		id := text(d["_id"])
		projectID := text(d["project"])
		p.add("Output", d, "asset", "asset", map[string]any{"project_id": p.ref("Project", projectID, "project"), "purpose": "export", "name": text(d["file_name"]), "path": p.Manifest.OutputPrefix + id + "/" + text(d["file_name"]), "status": "ready"})
		p.add("Output", d, "legacy_artifact", "legacy_artifacts", map[string]any{"project_id": p.ref("Project", projectID, "project"), "asset_id": p.id("Output", id, "asset")})
	}
}
