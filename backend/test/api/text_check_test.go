//go:build api

package api_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	testkit "poncis/backend/test"
)

func TestAPITextChecks(t *testing.T) {
	client := testkit.Session(t)
	w := newWorkspace(t, client)
	// Copied from the real development database: page 1894, source 18829
	// has an empty original and translation "艾露玛呀。"; source 18830 supplies
	// the second translation used as an unsaved user draft below.
	const savedOriginal = ""
	const savedTranslation = "艾露玛呀。"
	const draftTranslation = "你也知道我们公司\n每月会有一次\n内部的学习会吧?"
	page := client.Map(t, http.MethodPost, "/api/projects/"+w.projectID+"/pages", map[string]any{
		"name": "text-check-journey", "kind": "image",
	}, http.StatusCreated)
	pageID := responseID(t, page)
	t.Cleanup(func() { client.Must(t, http.MethodDelete, "/api/pages/"+pageID, nil, http.StatusNoContent) })
	addSource := func() string {
		return responseID(t, client.Map(t, http.MethodPost, "/api/pages/"+pageID+"/sources", map[string]any{"raw": savedOriginal}, http.StatusCreated))
	}
	missingID, blankID := addSource(), addSource()
	saveEditing(t, client, w.projectID, pageEdit{PageID: pageID, Entries: []entryEdit{{SourceID: blankID, Translation: &textEdit{Content: ""}}}})
	path := "/api/pages/" + pageID + "/check-text"
	type line struct {
		SourceID      string  `json:"source_id"`
		Field         string  `json:"field"`
		Source        string  `json:"source"`
		RecordID      string  `json:"record_id"`
		Target        string  `json:"target"`
		CheckedSource *string `json:"checked_source"`
		CheckedTarget *string `json:"checked_target"`
	}
	type report struct {
		PageID     string `json:"page_id"`
		TermBaseID string `json:"term_base_id"`
		Lines      []line `json:"lines"`
		Findings   []struct {
			SourceID    string `json:"source_id"`
			Before      string `json:"before"`
			After       string `json:"after"`
			Replacement string `json:"replacement"`
		} `json:"findings"`
		Skipped struct{ Missing, Blank, Stale int } `json:"skipped"`
	}

	t.Run("missing and blank saved translations are skipped without writing", func(t *testing.T) {
		before := readEditingPage(t, client, pageID)
		var result report
		client.JSON(t, http.MethodPost, path, map[string]any{"page_id": pageID}, http.StatusOK, &result)
		if result.PageID != pageID || result.TermBaseID == "" || len(result.Lines) != 0 || len(result.Findings) != 0 || result.Skipped.Missing != 1 || result.Skipped.Blank != 1 || result.Skipped.Stale != 0 {
			t.Fatal("empty translation check lost its exact skipped scope", result)
		}
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), before) {
			t.Fatal("checking blank translations changed the page")
		}
	})

	t.Run("real checking accepts empty originals and captures unsaved drafts without saving", func(t *testing.T) {
		savedID, proofID := addSource(), addSource()
		const savedProof, draftProof = "艾露玛。", "艾露玛，过来一下。"
		saveEditing(t, client, w.projectID, pageEdit{PageID: pageID, Entries: []entryEdit{
			{SourceID: savedID, Translation: &textEdit{Content: savedTranslation}},
			{SourceID: proofID, Translation: &textEdit{Content: savedTranslation}, Proof: &textEdit{Content: savedProof}},
		}})
		before := readEditingPage(t, client, pageID)
		drafts := []map[string]any{
			{"source_id": savedID, "source": savedOriginal, "target": draftTranslation},
			{"source_id": missingID, "target": savedTranslation},
			{"source_id": proofID, "target": "不应检查的旧译文草稿", "proof": draftProof},
		}
		var result report
		client.JSON(t, http.MethodPost, path, map[string]any{"page_id": pageID, "drafts": drafts}, http.StatusOK, &result)
		if result.PageID != pageID || len(result.Lines) != 3 || result.Skipped.Missing != 0 || result.Skipped.Blank != 1 {
			t.Fatal("real check omitted an untranslated original's user draft or checked a blank translation", result)
		}
		checked := make(map[string]line, len(result.Lines))
		for _, value := range result.Lines {
			checked[value.SourceID] = value
		}
		saved, exists := checked[savedID]
		var savedRecord, proofRecord *savedText
		for _, value := range before {
			if value.ID == savedID {
				savedRecord = value.Translation
			}
			if value.ID == proofID {
				proofRecord = value.Proof
			}
		}
		if !exists || savedRecord == nil || saved.Field != "translation" || saved.RecordID != savedRecord.ID || saved.Source != savedOriginal || saved.Target != savedTranslation || saved.CheckedSource == nil || *saved.CheckedSource != savedOriginal || saved.CheckedTarget == nil || *saved.CheckedTarget != draftTranslation {
			t.Fatal("check did not preserve saved source/translation baseline and inspected overrides", saved)
		}
		missing, exists := checked[missingID]
		if !exists || missing.Field != "translation" || missing.RecordID != "0" || missing.Target != "" || missing.CheckedSource != nil || missing.CheckedTarget == nil || *missing.CheckedTarget != savedTranslation {
			t.Fatal("draft-only translation was confused with a saved translation", missing)
		}
		proof, exists := checked[proofID]
		if !exists || proofRecord == nil || proof.Field != "proof" || proof.RecordID != proofRecord.ID || proof.Target != savedProof || proof.CheckedTarget == nil || *proof.CheckedTarget != draftProof {
			t.Fatal("check did not select the current proof and its draft", proof)
		}
		for _, finding := range result.Findings {
			value, known := checked[finding.SourceID]
			if !known || value.CheckedTarget == nil || finding.Before == "" || !strings.Contains(*value.CheckedTarget, finding.Before) || finding.Before == finding.After {
				t.Fatal("a model suggestion did not refer to the exact inspected draft", finding)
			}
			if finding.Replacement != "" && (strings.Count(*value.CheckedTarget, finding.Before) != 1 || finding.Replacement != strings.Replace(*value.CheckedTarget, finding.Before, finding.After, 1)) {
				t.Fatal("a whole-line suggestion does not preserve the checked draft", finding)
			}
		}
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), before) {
			t.Fatal("real model checking persisted an original, translation or proof")
		}
	})

	t.Run("scope and authorization errors do not run or mutate a check", func(t *testing.T) {
		otherPageID := createEditingPage(t, client, w.projectID)
		foreignID := responseID(t, client.Map(t, http.MethodPost, "/api/pages/"+otherPageID+"/sources", map[string]any{"raw": savedOriginal}, http.StatusCreated))
		before := readEditingPage(t, client, pageID)
		for _, body := range []map[string]any{
			{"page_id": otherPageID},
			{"page_id": pageID, "drafts": []map[string]any{{"source_id": foreignID, "target": savedTranslation}}},
			{"page_id": pageID, "drafts": []map[string]any{{"source_id": missingID, "target": savedTranslation}, {"source_id": missingID, "target": draftTranslation}}},
			{"page_id": pageID, "drafts": []map[string]any{{"source_id": missingID}}},
		} {
			client.Must(t, http.MethodPost, path, body, http.StatusBadRequest)
		}
		peer := testkit.SessionAs(t, testkit.Accounts(t)[1])
		peer.Must(t, http.MethodGet, "/api/pages/"+pageID, nil, http.StatusForbidden)
		peer.Must(t, http.MethodPost, path, map[string]any{"page_id": pageID}, http.StatusForbidden)
		peerID := responseID(t, peer.Map(t, http.MethodGet, "/api/me", nil, http.StatusOK))
		var roles []struct {
			ID           string `json:"id"`
			TemplateCode string `json:"template_code"`
		}
		client.JSON(t, http.MethodGet, "/api/teams/"+w.teamID+"/roles", nil, http.StatusOK, &roles)
		readerID := ""
		for _, role := range roles {
			if role.TemplateCode == "reader" {
				readerID = role.ID
			}
		}
		if readerID == "" {
			t.Fatal("the workspace has no reader role")
		}
		membership := client.Map(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{"user_id": peerID, "role_id": readerID, "expected_version": 0}, http.StatusOK)
		t.Cleanup(func() {
			client.Must(t, http.MethodPut, "/api/teams/"+w.teamID+"/members", map[string]any{"user_id": peerID, "role_id": readerID, "active": false, "expected_version": membership["version"]}, http.StatusOK)
		})
		peer.Must(t, http.MethodGet, "/api/pages/"+pageID, nil, http.StatusOK)
		peer.Must(t, http.MethodPost, path, map[string]any{"page_id": pageID}, http.StatusForbidden)
		testkit.New(t).Must(t, http.MethodPost, path, map[string]any{"page_id": pageID}, http.StatusUnauthorized)
		if !reflect.DeepEqual(readEditingPage(t, client, pageID), before) {
			t.Fatal("rejected checks changed the inspected page")
		}
	})
}
