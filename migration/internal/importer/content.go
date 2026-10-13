package importer

import (
	"fmt"
	"sort"
	"strings"
)

func (p *Plan) glossaries() {
	// Old user-owned banks have no current host identity. Preserve their snapshot,
	// and make any populated collection an explicit conversion decision, never silent loss.
	if len(p.data["Term"]) > 0 {
		p.issue("Term", "", "term_bank", "Populated legacy terms require an explicit hosted-term conversion map", true)
	}
}
func fileKind(d Document) string {
	switch number(d["type"]) {
	case 1:
		return "folder"
	case 2:
		return "image"
	case 3:
		return "text"
	default:
		return "attachment"
	}
}

// displayName initializes the title without changing the original filename or storage path.
func displayName(name, kind string) string {
	if kind == "folder" {
		return name
	}
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[:dot]
	}
	return name
}

// assetAvailability converts legacy workflow codes into storage-neutral facts.
// The original numeric code remains in the read-only source snapshot.
func assetAvailability(d Document) (status, access string, reason any) {
	status, access = "ready", "open"
	code := number(d["file_not_exist_reason"])
	if code != 0 {
		status = "unavailable"
		switch code {
		case 1:
			reason = "not_uploaded"
		case 2, 4:
			reason = "removed"
		default:
			reason = "missing"
		}
	}
	if number(d["safe_status"]) == 5 || code == 4 {
		access = "blocked"
	}
	return
}

func (p *Plan) files() {
	visited, visiting := map[string]bool{}, map[string]bool{}
	var folder func(string)
	folder = func(id string) {
		if visited[id] {
			return
		}
		if visiting[id] {
			p.issue("File", id, "parent", "Directory cycle", true)
			return
		}
		d, ok := p.index["File"][id]
		if !ok || fileKind(d) != "folder" {
			p.issue("File", id, "parent", "Parent folder missing", true)
			return
		}
		visiting[id] = true
		parent := text(d["parent"])
		if parent != "" {
			folder(parent)
			if pd, ok := p.index["File"][parent]; ok && text(pd["project"]) != text(d["project"]) {
				p.issue("File", id, "parent", "Cross-project parent", true)
			}
		}
		var parentID any
		if parent != "" {
			parentID = p.id("File", parent, "file")
		}
		p.add("File", d, "file", "files", map[string]any{"project_id": p.ref("Project", text(d["project"]), "project"), "parent_id": parentID, "name": text(d["name"]), "display_name": displayName(text(d["name"]), "folder"), "kind": "folder", "order_key": int64(len(visited) + 1)})
		visited[id] = true
		delete(visiting, id)
	}
	docs := append([]Document{}, p.data["File"]...)
	sort.Slice(docs, func(i, j int) bool {
		a, b := text(docs[i]["sort_name"]), text(docs[j]["sort_name"])
		if a == b {
			return text(docs[i]["_id"]) < text(docs[j]["_id"])
		}
		return a < b
	})
	for _, d := range docs {
		if fileKind(d) == "folder" {
			folder(text(d["_id"]))
		}
	}
	// A foreign key alone cannot reject a longer cycle in old revision pointers.
	revisionDone, revisionPath := map[string]bool{}, map[string]bool{}
	var checkRevision func(string)
	checkRevision = func(id string) {
		if id == "" || revisionDone[id] {
			return
		}
		if revisionPath[id] {
			p.issue("File", id, "old_revision", "Revision chain cycle", true)
			return
		}
		d, ok := p.index["File"][id]
		if !ok {
			return
		}
		revisionPath[id] = true
		checkRevision(text(d["old_revision"]))
		delete(revisionPath, id)
		revisionDone[id] = true
	}
	for _, d := range docs {
		checkRevision(text(d["_id"]))
	}
	groups := map[string][]Document{}
	groupByOld := map[string]string{}
	for _, d := range docs {
		if fileKind(d) == "folder" {
			continue
		}
		id := text(d["_id"])
		group := p.Manifest.FileGroups[id]
		if group == "" {
			group = text(d["project"]) + "/" + text(d["parent"]) + "/" + text(d["name"])
		}
		groups[group] = append(groups[group], d)
		groupByOld[id] = group
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := groups[keys[i]][0], groups[keys[j]][0]
		ak, bk := text(a["dir_sort_name"]), text(b["dir_sort_name"])
		if ak == bk {
			ak, bk = text(a["sort_name"]), text(b["sort_name"])
		}
		if ak == bk {
			return keys[i] < keys[j]
		}
		return ak < bk
	})
	projectNames := map[string]map[string]string{}
	projectPages := map[string]int{}
	for _, group := range keys {
		versions := groups[group]
		sort.Slice(versions, func(i, j int) bool {
			a, b := number(versions[i]["revision"]), number(versions[j]["revision"])
			if a == b {
				return text(versions[i]["_id"]) < text(versions[j]["_id"])
			}
			return a < b
		})
		first := versions[0]
		logicalOld := text(first["_id"])
		logicalID := p.id("File", logicalOld, "file")
		projectID := text(first["project"])
		parent := text(first["parent"])
		var parentID any
		if parent != "" {
			parentID = p.ref("File", parent, "file")
			if pd, ok := p.index["File"][parent]; !ok || fileKind(pd) != "folder" {
				p.issue("File", logicalOld, "parent", "Parent must be folder", true)
			}
		}
		fileRow := len(p.rows)
		p.add("File", first, "file", "files", map[string]any{"project_id": p.ref("Project", projectID, "project"), "parent_id": parentID, "name": text(first["name"]), "display_name": displayName(text(first["name"]), fileKind(first)), "kind": fileKind(first), "order_key": int64(len(p.rows))})
		active := []string{}
		for i, d := range versions {
			id := text(d["_id"])
			if text(d["project"]) != projectID || fileKind(d) != fileKind(first) {
				p.issue("File", id, "old_revision", "Conflicting file group", true)
			}
			prev := text(d["old_revision"])
			var previous any
			if prev != "" {
				if groupByOld[prev] != group {
					p.issue("File", id, "old_revision", "Revision chain crosses logical file", true)
				} else {
					previous = p.id("File", prev, "file_version")
				}
			}
			var asset any
			if save := text(d["save_name"]); save != "" {
				status, access, reason := assetAvailability(d)
				asset = p.id("File", id, "asset")
				p.add("File", d, "asset", "assets", map[string]any{"project_id": p.ref("Project", projectID, "project"), "purpose": map[string]string{"image": "source_image", "text": "source_text", "attachment": "attachment"}[fileKind(d)], "name": text(d["name"]), "display_name": displayName(text(d["name"]), fileKind(d)), "path": p.Manifest.FilePrefix + save, "status": status, "access_state": access, "unavailable_reason": reason, "retention": "protected"})
				p.metadata = append(p.metadata, metadataRow{Table: "asset_origins", Values: map[string]any{"asset_id": asset, "legacy_md5": text(d["md5"])}})
			}
			p.add("File", d, "file_version", "file_versions", map[string]any{"file_id": logicalID, "project_id": p.ref("Project", projectID, "project"), "version_no": i + 1, "previous_version_id": nil, "asset_id": asset, "created_at": nil})
			if previous != nil && !p.existing["File/"+id+"/file_version"] {
				p.updates = append(p.updates, update{`UPDATE file_versions SET previous_version_id=$2 WHERE id=$1`, []any{p.id("File", id, "file_version"), previous}})
			}
			if boolean(d["activated"]) {
				active = append(active, id)
			}
		}
		chosen := p.Manifest.ActiveVersions[group]
		if chosen != "" {
			if groupByOld[chosen] != group {
				p.issue("File", logicalOld, "activated", "Activation manifest is outside file group", true)
			}
		} else if len(active) == 1 {
			chosen = active[0]
		} else if len(active) > 1 {
			p.issue("File", logicalOld, "activated", "Multiple active versions require manifest resolution", true)
		} else {
			p.issue("File", logicalOld, "activated", "No active version; historical group retained", false)
		}
		// Intake checks never rename or discard source records to fit the destination.
		name := text(first["name"])
		if chosen != "" {
			name = text(p.index["File"][chosen]["name"])
		}
		// Insert the resolved name immediately, avoiding transient collisions with another page's
		// inactive historical name before the later active-version reference updates.
		p.rows[fileRow].Values["name"] = name
		p.rows[fileRow].Values["display_name"] = displayName(name, fileKind(first))
		if projectNames[projectID] == nil {
			projectNames[projectID] = map[string]string{}
		}
		if previous, exists := projectNames[projectID][name]; exists {
			p.issue("File", logicalOld, "name", "Duplicate physical filename in project: "+name+" (also "+previous+")", true)
		}
		projectNames[projectID][name] = logicalOld
		if kind := fileKind(first); kind == "image" || kind == "text" {
			projectPages[projectID]++
			if projectPages[projectID] == 257 {
				p.issue("Project", projectID, "files", "Project exceeds 256 pages; an explicit source grouping decision is required", true)
			}
		}
		if chosen != "" && !p.existing["File/"+logicalOld+"/file"] {
			p.updates = append(p.updates, update{`UPDATE files SET active_version_id=$2,name=$3,display_name=$4 WHERE id=$1`, []any{logicalID, p.id("File", chosen, "file_version"), name, displayName(name, fileKind(first))}})
		}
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
	for _, d := range docs {
		id := text(d["_id"])
		fileID := text(d["file"])
		rankKey := fileID + fmt.Sprint(number(d["rank"]))
		if ranks[rankKey] {
			p.issue("Source", id, "rank", "Duplicate rank ordered by legacy ID", false)
		}
		ranks[rankKey] = true
		file := p.index["File"][fileID]
		projectID := p.sourceProject(d)
		if fileKind(file) != "image" && fileKind(file) != "text" {
			p.issue("Source", id, "file", "Source belongs to a non-translatable file", true)
		}
		req := "required"
		if fileKind(file) == "text" && strings.TrimSpace(text(d["content"])) == "" {
			req = "separator"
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
		p.add("Source", d, "source", "sources", map[string]any{"file_version_id": p.ref("File", fileID, "file_version"), "project_id": p.ref("Project", projectID, "project"), "content": text(d["content"]), "order_key": number(d["rank"]), "x": x, "y": y, "position_type": placement, "requirement": req})
		p.add("Source", d, "source_history", "source_history", map[string]any{"source_id": p.id("Source", id, "source"), "content": text(d["content"]), "x": x, "y": y, "position_type": placement, "source_version": 1, "editor_name": p.editorName(text(d["user"])), "occurred_at": nil})
	}
	for _, d := range p.data["Tip"] {
		oldSource := text(d["source"])
		src, ok := p.index["Source"][oldSource]
		if !ok {
			p.issue("Tip", text(d["_id"]), "source", "Comment source missing", true)
			continue
		}
		fields := map[string]any{"source_id": p.ref("Source", oldSource, "source"), "project_id": p.ref("Project", p.sourceProject(src), "project"), "target_id": p.ref("Target", text(d["target"]), "target"), "content": text(d["content"]), "user_id": p.optionalUser(text(d["user"]))}
		if t := timestamp(d["create_time"]); t != nil {
			fields["created_at"] = t
		}
		if t := timestamp(d["edit_time"]); t != nil {
			fields["updated_at"] = t
		}
		p.add("Tip", d, "comment", "comments", fields)
	}
}
func (p *Plan) translations() {
	// Legacy rows are grouped by source and target: only one of them becomes the current row.
	groups, order := map[string][]Document{}, []string{}
	for _, d := range p.data["Translation"] {
		id := text(d["_id"])
		sourceID, targetID := text(d["source"]), text(d["target"])
		src, ok := p.index["Source"][sourceID]
		if !ok {
			p.issue("Translation", id, "source", "Translation source missing", true)
			continue
		}
		projectID := p.sourceProject(src)
		if target, ok := p.index["Target"][targetID]; !ok || text(target["project"]) != projectID {
			p.issue("Translation", id, "target", "Translation target is outside source project", true)
		}
		if _, seen := groups[sourceID+targetID]; !seen {
			order = append(order, sourceID+targetID)
		}
		groups[sourceID+targetID] = append(groups[sourceID+targetID], d)
	}
	for _, scope := range order {
		rows := groups[scope]
		// Newest member wins: edit_time, then create_time, then the legacy id for a stable order.
		sort.SliceStable(rows, func(i, j int) bool {
			left, right := timestamp(rows[i]["edit_time"]), timestamp(rows[j]["edit_time"])
			if left == nil {
				left = timestamp(rows[i]["create_time"])
			}
			if right == nil {
				right = timestamp(rows[j]["create_time"])
			}
			if left != nil && right != nil && !left.Equal(*right) {
				return left.After(*right)
			}
			if left != nil && right == nil {
				return true
			}
			if left == nil && right != nil {
				return false
			}
			return text(rows[i]["_id"]) > text(rows[j]["_id"])
		})
		winner := rows[0]
		var winnerID int64
		sourceID, targetID := text(winner["source"]), text(winner["target"])
		projectID := p.sourceProject(p.index["Source"][sourceID])
		winnerID = p.id("Translation", text(winner["_id"]), "translation")
		// Every legacy identity resolves to that one current row before any row is planned.
		for _, d := range rows {
			p.ids["Translation/"+text(d["_id"])+"/translation"] = winnerID
		}
		for _, d := range rows {
			id := text(d["_id"])
			draft, proof := text(d["content"]), text(d["proofread_content"])
			content := draft
			editor := text(d["user"])
			if proof != "" {
				content = proof
				editor = text(d["proofreader"])
			}
			chosen := boolean(d["selected"])
			isWinner := id == text(winner["_id"])
			var archiveID int64
			if isWinner {
				if chosen && content == "" {
					p.issue("Translation", id, "selected", "Empty selection", true)
				}
				p.add("Translation", d, "translation", "translations", map[string]any{"project_id": p.ref("Project", projectID, "project"), "source_id": p.ref("Source", sourceID, "source"), "target_id": p.ref("Target", targetID, "target"), "contributor_id": p.user(text(d["user"]), "translation:"+id), "content": content, "selected": chosen, "selector_id": p.optionalUser(text(d["selector"])), "selected_at": nil, "source_text_version": 1, "updated_by": p.optionalUser(editor), "created_at": timestamp(d["create_time"]), "updated_at": timestamp(d["edit_time"])})
			} else {
				// The losing row keeps its whole document as read-only migration evidence.
				archiveID = p.id("Translation", id, "translation_archive")
				// An already recorded archive keeps its identity, and a changed snapshot still blocks.
				archiveKey, archiveHash := "Translation/"+id+"/translation_archive", hashDoc(d)
				if p.existing[archiveKey] && p.hashes[archiveKey] != archiveHash {
					p.issue("Translation", id, "_id", "Imported source changed; old snapshots cannot overwrite new edits", true)
				}
				p.rows = append(p.rows, row{Model: "Translation", OldID: id, Kind: "translation_archive", Table: "translation_merge_archive", Values: map[string]any{"original_translation_id": archiveID, "retained_translation_id": winnerID, "project_id": p.ref("Project", projectID, "project"), "source_id": p.ref("Source", sourceID, "source"), "target_id": p.ref("Target", targetID, "target"), "translation_snapshot": d}, MappingID: archiveID, Hash: archiveHash, Existing: p.existing[archiveKey]})
				p.Report.ImportedCounts["translation_merge_archive"]++
				// Its legacy identity still maps to the surviving current row, and never inserts one.
				p.add("Translation", d, "translation", "translations", map[string]any{})
				p.rows[len(p.rows)-1].MappingOnly = true
				p.Report.ImportedCounts["translations"]--
			}
		}
		// The current row already exists when histories are inserted. Plan older
		// member drafts first and the winner's formal value last, so retention
		// always keeps the current value, including an explicitly empty one.
		currentField := "content"
		if text(winner["proofread_content"]) != "" {
			currentField = "proofread_content"
		}
		for i := len(rows) - 1; i >= 0; i-- {
			d := rows[i]
			id := text(d["_id"])
			for _, field := range []string{"content", "proofread_content"} {
				body := text(d[field])
				current := i == 0 && field == currentField
				if body == "" && !current {
					continue
				}
				author := text(d["user"])
				if field == "proofread_content" {
					author = text(d["proofreader"])
				}
				ref := map[string]any{"legacy_id": id, "field": field}
				if i != 0 {
					ref["original_translation_id"] = p.id("Translation", id, "translation_archive")
				}
				fields := map[string]any{"translation_id": winnerID, "content": body, "translation_version": nil, "editor_name": p.editorName(author), "occurred_at": timestamp(d["edit_time"])}
				if current {
					fields["translation_version"] = 1
					fields["selected"] = boolean(d["selected"])
				}
				if at := timestamp(d["edit_time"]); at != nil {
					fields["recorded_at"] = at
				}
				p.add("Translation", d, "history:"+field, "translation_history", fields)
				p.metadata = append(p.metadata, metadataRow{Table: "translation_history_origins", Values: map[string]any{"history_id": p.id("Translation", id, "history:"+field), "migration_ref": ref}})
			}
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
		p.add("Output", d, "asset", "assets", map[string]any{"project_id": p.ref("Project", projectID, "project"), "purpose": "export", "name": text(d["file_name"]), "display_name": displayName(text(d["file_name"]), "attachment"), "path": p.Manifest.OutputPrefix + id + "/" + text(d["file_name"]), "status": "ready", "retention": "protected"})
		p.add("Output", d, "legacy_artifact", "legacy_artifacts", map[string]any{"project_id": p.ref("Project", projectID, "project"), "target_id": p.ref("Target", text(d["target"]), "target"), "asset_id": p.id("Output", id, "asset")})
	}
}
