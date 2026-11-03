package automation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/editing"
)

type checkRepository struct {
	snapshot CheckSnapshot
	reads    int
}

func (r *checkRepository) CheckSnapshot(context.Context, CheckRequest) (CheckSnapshot, error) {
	r.reads++
	return r.snapshot, nil
}

type checkModel func(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error)

func (f checkModel) CheckText(ctx context.Context, in TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
	return f(ctx, in)
}

func savedCheckSnapshot() CheckSnapshot {
	return CheckSnapshot{
		Page:            editing.PageState{Page: editing.Page{ID: 11, ProjectID: 10, Kind: "image"}},
		LanguagePair:    LanguagePair{ProjectID: 10, Source: "ja", Target: "zh-CN"},
		TermBaseID:      20,
		TermBaseVersion: 4,
		Lines: []CheckSource{{SourceID: 9007199254740993, Source: "Tokyo",
			TranslationID: 31, Target: "东惊"}},
		Terms: []TermReference{{Source: "Tokyo", Target: "东京", Type: 999}},
	}
}

func TestTextCheckReportsSuggestionsWithoutChangingSavedText(t *testing.T) {
	repository := &checkRepository{snapshot: savedCheckSnapshot()}
	before := repository.snapshot.Lines[0]
	service, err := NewCheckService(repository, checkModel(func(_ context.Context, in TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
		if in.SourceLanguage != "ja" || in.TargetLanguage != "zh-CN" || !reflect.DeepEqual(in.Lines, []CheckLine{{SourceID: before.SourceID, Source: before.Source, Field: CheckTranslation, RecordID: before.TranslationID, Target: before.Target}}) || len(in.Terms) != 1 {
			t.Fatalf("checker did not receive saved page text and its glossary: %+v", in)
		}
		return []TextCheckFinding{{SourceID: before.SourceID, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东京", Reason: "术语表使用东京"}}, ModelMetadata{Model: "synthetic"}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11})
	if err != nil || report.TermBaseID != 20 || report.TermBaseVersion != 4 || report.Metadata.Model != "synthetic" || len(report.Findings) != 1 || report.Findings[0].Replacement != "东京" || report.Lines[0] != (CheckLine{SourceID: before.SourceID, Source: before.Source, Field: CheckTranslation, RecordID: before.TranslationID, Target: before.Target}) {
		t.Fatalf("incorrect immutable check report: %+v, %v", report, err)
	}
	if repository.reads != 1 || repository.snapshot.Lines[0] != before {
		t.Fatal("checking changed its saved text or read an unrelated snapshot")
	}
}

func TestTextCheckSkipsMissingBlankAndStaleTranslationsWithoutCallingModel(t *testing.T) {
	snapshot := savedCheckSnapshot()
	snapshot.Lines = []CheckSource{
		{SourceID: 1},
		{SourceID: 2, TranslationID: 22, Target: " \t"},
	}
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11})
	if err != nil || report.Lines == nil || len(report.Lines) != 0 || report.Findings == nil || len(report.Findings) != 0 || report.Skipped != (CheckSkipped{Missing: 1, Blank: 1}) {
		t.Fatalf("ineligible text was inspected or empty report was lost: %+v, %v", report, err)
	}
}

func TestTextCheckRejectsUnwritablePageAndBadScopeBeforeInference(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*CheckSnapshot)
		code   biz.Code
	}{
		{"archived project", func(s *CheckSnapshot) { s.Page.ProjectArchived = true }, biz.CodeConflict},
		{"folder", func(s *CheckSnapshot) { s.Page.Page.Kind = "folder" }, biz.CodeInvalid},
		{"other file", func(s *CheckSnapshot) { s.Page.Page.ID = 15 }, biz.CodeInvalid},
		{"other project", func(s *CheckSnapshot) { s.LanguagePair.ProjectID = 15 }, biz.CodeInvalid},
	} {
		t.Run(row.name, func(t *testing.T) {
			snapshot := savedCheckSnapshot()
			row.change(&snapshot)
			service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
				t.Fatal("invalid page reached the model")
				return nil, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Check(context.Background(), CheckRequest{PageID: 11})
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != row.code {
				t.Fatalf("wanted %s, got %v", row.code, err)
			}
		})
	}
	if _, err := NewCheckService(nil, nil); err == nil {
		t.Fatal("missing snapshot repository accepted")
	}
	repository := &checkRepository{}
	service, _ := NewCheckService(repository, nil)
	if _, err := service.Check(context.Background(), CheckRequest{}); err == nil || repository.reads != 0 {
		t.Fatal("invalid request entered the repository")
	}
}

func TestTextCheckKeepsOnlyEvidenceAndLeavesRepeatedFragmentForManualEditing(t *testing.T) {
	lines := []CheckLine{{Field: CheckTranslation, SourceID: 1, Source: "Tokyo", Target: "东惊很热闹"}, {Field: CheckTranslation, SourceID: 2, Target: "东惊，东惊"}, {Field: CheckTranslation, SourceID: 3, Target: strings.Repeat("a", 99999) + "x"}}
	terms := []TermReference{{Source: "Tokyo", Target: "东京", Type: 999}}
	valid := TextCheckFinding{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东京", Reason: "术语一致性"}
	duplicate := valid
	duplicate.Reason = "同样的修正但理由不同"
	findings := []TextCheckFinding{
		valid, duplicate,
		{SourceID: 2, Field: CheckTranslation, Kind: "typo", Before: "东惊", After: "东京", Reason: "歧义位置"},
		{SourceID: 99, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东京", Reason: "其他页"},
		{SourceID: 1, Field: CheckTranslation, Kind: "style", Before: "东惊", After: "东京", Reason: "不属于检查范围"},
		{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "不存在", After: "东京", Reason: "没有证据"},
		{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东惊", Reason: "没有改动"},
		{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "东惊", After: " ", Reason: "空改动"},
		{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东京"},
		{SourceID: 3, Field: CheckTranslation, Kind: "typo", Before: "x", After: "xx", Reason: "会越过正文限制"},
	}
	kept, filtered, err := checkFindings(findings, lines, terms)
	if err != nil || len(kept) != 2 || filtered != 8 || kept[0].Replacement != "东京很热闹" || kept[1].Replacement != "" {
		t.Fatalf("unsafe suggestion survived or ambiguous text was replaced: %+v, filtered=%d, %v", kept, filtered, err)
	}
	if _, _, err := checkFindings(make([]TextCheckFinding, MaxCheckFindings+1), lines, terms); err == nil {
		t.Fatal("unbounded model output accepted")
	}
}

func TestTextCheckReplacementLimitCountsUnicodeCharacters(t *testing.T) {
	for _, character := range []struct{ name, value string }{{"English", "a"}, {"Chinese", "文"}, {"supplementary", "𠮷"}} {
		t.Run(character.name, func(t *testing.T) {
			text := " " + strings.Repeat(character.value, editing.MaxBodyCharacters-5) + "x\r\n "
			for _, after := range []string{"正", "正𠮷"} {
				findings := []TextCheckFinding{{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "x", After: after, Reason: "修改一个字符"}}
				kept, filtered, err := checkFindings(findings, []CheckLine{{Field: CheckTranslation, SourceID: 1, Target: text}}, nil)
				if err != nil {
					t.Fatal(err)
				}
				if after == "正" {
					if len(kept) != 1 || filtered != 0 || kept[0].Replacement != strings.Replace(text, "x", after, 1) {
						t.Fatal("legal Unicode replacement was filtered or its whitespace changed")
					}
				} else if len(kept) != 0 || filtered != 1 {
					t.Fatal("replacement exceeded the saved body character limit")
				}
			}
		})
	}
}

func TestTextCheckFindingFragmentsUseTheSavedCharacterLimit(t *testing.T) {
	for _, field := range []string{"before", "after", "reason"} {
		t.Run(field, func(t *testing.T) {
			finding := TextCheckFinding{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "x", After: "正", Reason: "纠错"}
			text := "x"
			oversized := strings.Repeat("文", 667) // 2,001 UTF-8 bytes, within the saved character limit.
			switch field {
			case "before":
				finding.Before, text = oversized, oversized
			case "after":
				finding.After = oversized
			case "reason":
				finding.Reason = oversized
			}
			kept, filtered, err := checkFindings([]TextCheckFinding{finding}, []CheckLine{{Field: CheckTranslation, SourceID: 1, Target: text}}, nil)
			if err != nil || len(kept) != 1 || filtered != 0 {
				t.Fatalf("an undocumented byte limit rejected a usable correction: findings=%d, filtered=%d, error=%v", len(kept), filtered, err)
			}
		})
	}
}

func TestTextCheckAcceptsMinimalDeletionAndOptionalReason(t *testing.T) {
	for _, row := range []struct{ target, before, after, expected string }{
		{"天气睛朗", "睛", "晴", "天气晴朗"},
		{"好好早上好", "好好", "", "早上好"},
	} {
		finding := TextCheckFinding{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: row.before, After: row.after}
		kept, filtered, err := checkFindings([]TextCheckFinding{finding}, []CheckLine{{Field: CheckTranslation, SourceID: 1, Target: row.target}}, nil)
		if err != nil || filtered != 0 || len(kept) != 1 || kept[0].Replacement != row.expected {
			t.Fatalf("valid correction required invented text or an explanation: %+v, %d, %v", kept, filtered, err)
		}
	}
}

func TestTextCheckRestoresApprovedTermsAcrossWritingSystems(t *testing.T) {
	finding := TextCheckFinding{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "西德", After: "Sid"}
	kept, filtered, err := checkFindings([]TextCheckFinding{finding}, []CheckLine{{Field: CheckTranslation, SourceID: 1, Source: "シド", Target: "西德来了"}}, []TermReference{{Source: "シド", Target: "Sid"}})
	if err != nil || filtered != 0 || len(kept) != 1 || kept[0].Replacement != "Sid来了" {
		t.Fatalf("byte-length guessing rejected the approved translation: %+v, %d, %v", kept, filtered, err)
	}
}

func TestTextCheckTermsFollowTheBankInsteadOfTheTargetWritingSystem(t *testing.T) {
	snapshot := savedCheckSnapshot()
	snapshot.LanguagePair.Target = "zh-TW"
	snapshot.Lines = []CheckSource{
		{SourceID: 1, Source: "私たちは 新婚夫婦 だったな「シド」", Target: "我們是『新婚夫妇』。错", TranslationID: 31},
		{SourceID: 2, Source: "新婚夫婦", Target: "新婚夫婦", TranslationID: 32},
		{SourceID: 3, Source: "別の台詞", Target: "东惊", TranslationID: 33},
	}
	snapshot.Terms = []TermReference{{Source: "新婚夫婦", Target: "新婚夫妇", Type: 999}, {Source: "Tokyo", Target: "东京", Type: 999}}
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
		return []TextCheckFinding{
			{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: "新婚夫妇", After: "新婚夫婦", Reason: "目标语言是繁体"},
			{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "夫妇", After: "夫婦", Reason: "误判正确术语为错别字"},
			{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "婚夫", After: "婚蜜夫", Reason: "不可在正确术语内部插入文字"},
			{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "妇』。错", After: "妇』。正", Reason: "修正术语之后的错别字"},
			{SourceID: 2, Field: CheckTranslation, Kind: "term", Before: "新婚夫婦", After: "新婚夫妇", Reason: "以术语表已定译法为准"},
			{SourceID: 3, Field: CheckTranslation, Kind: "term", Before: "东惊", After: "东京", Reason: "其他原文的术语不能套用本行"},
			{SourceID: 3, Field: CheckTranslation, Kind: "typo", Before: "东惊", After: "东京", Reason: "原文未命中术语时仍允许独立的错别字建议"},
		}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11})
	if err != nil || report.Filtered != 4 || len(report.Findings) != 3 {
		t.Fatalf("incorrect authoritative terminology filtering: %+v, %v", report, err)
	}
	if report.Findings[0].Replacement != "我們是『新婚夫妇』。正" || report.Findings[1].Replacement != "新婚夫妇" || report.Findings[2].Kind != "typo" {
		t.Fatalf("valid corrections were altered: %+v", report.Findings)
	}
}

func TestTextCheckRestoresTermsInsideCompositeNamesAndDrafts(t *testing.T) {
	for _, row := range []struct {
		name        string
		target      string
		before      string
		after       string
		replacement string
	}{
		{"compound name", "席得·克萊夫", "席得·克萊夫", "席德·克萊夫", "席德·克萊夫"},
		{"smallest character", "席得·克萊夫", "得", "德", "席德·克萊夫"},
		{"insert missing character", "席·克萊夫", "席", "席德", "席德·克萊夫"},
		{"delete extra character", "席得德·克萊夫", "得德", "德", "席德·克萊夫"},
		{"name inside prose", "這是席得·克萊夫的案件", "席得·克萊夫", "席德·克萊夫", "這是席德·克萊夫的案件"},
		{"repeated compound name", "席得·克萊夫與席得·克萊夫", "席得·克萊夫", "席德·克萊夫", ""},
		{"repeated character", "席得·克萊夫獲得線索", "得", "德", ""},
	} {
		t.Run(row.name, func(t *testing.T) {
			snapshot := savedCheckSnapshot()
			snapshot.Lines[0].Source, snapshot.Lines[0].Target = "シド・クラフトの最終推理", "席德·克萊夫"
			snapshot.Terms = []TermReference{{Source: "シド", Target: "席德", Type: 999}}
			service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
				if input.Lines[0].Target != row.target {
					t.Fatal("name correction inspected saved text instead of the live draft")
				}
				return []TextCheckFinding{{SourceID: snapshot.Lines[0].SourceID, Field: CheckTranslation, Kind: "term", Before: row.before, After: row.after, Reason: "シド的已定译法是席德"}}, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			report, err := service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: []CheckDraft{{SourceID: snapshot.Lines[0].SourceID, Target: &row.target}}})
			if err != nil || report.Filtered != 0 || len(report.Findings) != 1 || report.Findings[0].Replacement != row.replacement {
				t.Fatalf("legitimate name correction was lost or ambiguous text replaced: %+v, %v", report, err)
			}
			if report.Lines[0].Target != "席德·克萊夫" || report.Lines[0].CheckedTarget == nil || *report.Lines[0].CheckedTarget != row.target {
				t.Fatal("name correction changed the saved baseline")
			}
		})
	}
}

func TestTextCheckTermCorrectionCannotRewriteTextOutsideTheRecoveredTerm(t *testing.T) {
	for _, row := range []struct {
		name   string
		target string
		before string
		after  string
	}{
		{"second part of name", "席得·克萊夫", "席得·克萊夫", "席德·克萊福"},
		{"adjacent punctuation", "席得。", "席得。", "席德！"},
		{"other prose", "我是席得·克萊夫", "我是席得·克萊夫", "他是席德·克萊夫"},
		{"new suffix", "席得·克萊夫", "席得·克萊夫", "席德·克萊夫先生"},
		{"approved word added after unrelated edit", "席得·克萊夫", "席得·克萊夫", "席多·席德"},
		{"already correct term with unrelated insertion", "席德·克萊夫", "席德", "席德！"},
	} {
		t.Run(row.name, func(t *testing.T) {
			findings := []TextCheckFinding{{SourceID: 1, Field: CheckTranslation, Kind: "term", Before: row.before, After: row.after, Reason: "不能仅因结果含有席德就通过"}}
			kept, filtered, err := checkFindings(findings, []CheckLine{{Field: CheckTranslation, SourceID: 1, Source: "シド・クラフト", Target: row.target}}, []TermReference{{Source: "シド", Target: "席德", Type: 999}})
			if err != nil || filtered != 1 || len(kept) != 0 {
				t.Fatalf("unrelated rewrite survived the terminology boundary: %+v, %d, %v", kept, filtered, err)
			}
		})
	}
}

func TestTextCheckProtectsCorrectTermsBeyondTheModelGlossaryBudget(t *testing.T) {
	snapshot := savedCheckSnapshot()
	var source []string
	snapshot.Terms = nil
	for i := 0; i < 8; i++ {
		word := fmt.Sprintf("語%d", i)
		source = append(source, word)
		snapshot.Terms = append(snapshot.Terms, TermReference{Source: word, Target: fmt.Sprintf("词%d", i), Tip: strings.Repeat("a", 4050), Type: 999})
	}
	source = append(source, "新婚夫婦")
	snapshot.Terms = append(snapshot.Terms, TermReference{Source: "新婚夫婦", Target: "新婚夫妇", Tip: strings.Repeat("a", 1000), Type: 999})
	snapshot.Lines[0].Source, snapshot.Lines[0].Target = strings.Join(source, " "), "新婚夫妇"
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
		if len(input.Terms) != 8 {
			t.Fatalf("test did not exercise the real glossary budget: %d terms", len(input.Terms))
		}
		return []TextCheckFinding{{SourceID: snapshot.Lines[0].SourceID, Field: CheckTranslation, Kind: "typo", Before: "新婚夫妇", After: "新婚夫婦", Reason: "不得因预算截断破坏已定译法"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11})
	if err != nil || !report.GlossaryTruncated || report.Filtered != 1 || len(report.Findings) != 0 {
		t.Fatalf("truncated glossary weakened authoritative protection: %+v, %v", report, err)
	}
}

func TestTextCheckProtectsEveryCorrectOccurrenceOfAnAmbiguousFragment(t *testing.T) {
	lines := []CheckLine{{Field: CheckTranslation, SourceID: 1, Source: "Tokyo", Target: "东惊，东京"}}
	findings := []TextCheckFinding{{SourceID: 1, Field: CheckTranslation, Kind: "typo", Before: "东", After: "冬", Reason: "第一次不是术语但第二次已正确"}}
	kept, filtered, err := checkFindings(findings, lines, []TermReference{{Source: "Tokyo", Target: "东京", Type: 999}})
	if err != nil || filtered != 1 || len(kept) != 0 {
		t.Fatalf("ambiguous fragment could damage an already-correct term: %+v, %d, %v", kept, filtered, err)
	}
}

func TestTextCheckUsesUnsavedDraftsAndReturnsTheirSavedBaseline(t *testing.T) {
	snapshot := savedCheckSnapshot()
	snapshot.Terms = []TermReference{{Source: "新婚夫婦", Target: "新婚夫妇", Type: 999}}
	before := snapshot.Lines[0]
	source, target := "私たちは新婚夫婦", "我們是新婚夫婦"
	repository := &checkRepository{snapshot: snapshot}
	service, err := NewCheckService(repository, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
		if len(input.Lines) != 1 || input.Lines[0].Source != source || input.Lines[0].Target != target || len(input.Terms) != 1 {
			t.Fatalf("unsaved text did not reach inference and relevant glossary matching: %+v", input)
		}
		return []TextCheckFinding{{SourceID: before.SourceID, Field: CheckTranslation, Kind: "term", Before: "新婚夫婦", After: "新婚夫妇", Reason: "术语表使用新婚夫妇"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: []CheckDraft{{SourceID: before.SourceID, Source: &source, Target: &target}}})
	if err != nil || len(report.Lines) != 1 || len(report.Findings) != 1 || report.Findings[0].Replacement != "我們是新婚夫妇" {
		t.Fatalf("draft check failed: %+v, %v", report, err)
	}
	line := report.Lines[0]
	if line.Source != before.Source || line.Target != before.Target || line.CheckedSource == nil || *line.CheckedSource != source || line.CheckedTarget == nil || *line.CheckedTarget != target {
		t.Fatalf("report lost the baseline or checked draft: %+v", line)
	}
	source, target = "later source draft", "later translation draft"
	if *line.CheckedSource != "私たちは新婚夫婦" || *line.CheckedTarget != "我們是新婚夫婦" || repository.snapshot.Lines[0] != before {
		t.Fatal("checking changed saved text or retained mutable request pointers")
	}
}

func TestTextCheckUsesExtractedSourceContextWithoutChangingTheSavedSourceOrTranslation(t *testing.T) {
	snapshot := savedCheckSnapshot()
	snapshot.Lines[0].Source, snapshot.Lines[0].Target = "", "我不想数……"
	snapshot.Terms = nil
	before := snapshot.Lines[0]
	extracted := "負けたくない……"
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
		if len(input.Lines) != 1 || input.Lines[0].Source != extracted || input.Lines[0].Target != before.Target {
			t.Fatalf("extracted source context did not reach the checker: %+v", input)
		}
		return []TextCheckFinding{{SourceID: before.SourceID, Field: CheckTranslation, Kind: "typo", Before: "数", After: "输", Reason: "原文表达不想输，用字与原意不符"}}, ModelMetadata{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	report, err := service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: []CheckDraft{{SourceID: before.SourceID, Source: &extracted}}})
	if err != nil || len(report.Findings) != 1 || report.Findings[0].Replacement != "我不想输……" {
		t.Fatalf("source-supported wrong-character suggestion was lost: %+v, %v", report, err)
	}
	line := report.Lines[0]
	if line.Source != "" || line.Target != before.Target || line.CheckedSource == nil || *line.CheckedSource != extracted || line.CheckedTarget != nil {
		t.Fatalf("extracted context replaced the persisted baseline: %+v", line)
	}
}

func TestTextCheckTargetDraftCanSupplyMissingTranslations(t *testing.T) {
	for _, row := range []struct {
		name    string
		change  func(*CheckSource)
		draft   CheckDraft
		checked bool
		skipped CheckSkipped
	}{
		{"missing translation with target draft", func(line *CheckSource) { line.TranslationID, line.Target = 0, "" }, CheckDraft{Target: new("东惊")}, true, CheckSkipped{}},
		{"missing translation with source draft only", func(line *CheckSource) { line.TranslationID = 0 }, CheckDraft{Source: new("Tokyo")}, false, CheckSkipped{Missing: 1}},
		{"cleared target draft", func(*CheckSource) {}, CheckDraft{Target: new("")}, false, CheckSkipped{Blank: 1}},
		{"cleared source draft", func(*CheckSource) {}, CheckDraft{Source: new("")}, true, CheckSkipped{}},
	} {
		t.Run(row.name, func(t *testing.T) {
			snapshot := savedCheckSnapshot()
			row.change(&snapshot.Lines[0])
			row.draft.SourceID = snapshot.Lines[0].SourceID
			calls := 0
			service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
				calls++
				if row.draft.Source != nil && input.Lines[0].Source != *row.draft.Source {
					t.Fatal("empty source override was ignored")
				}
				return nil, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			report, err := service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: []CheckDraft{row.draft}})
			if err != nil || (calls == 1) != row.checked || report.Skipped != row.skipped {
				t.Fatalf("incorrect draft eligibility: calls=%d, report=%+v, %v", calls, report, err)
			}
			if row.checked && (len(report.Lines) != 1 || report.Lines[0].RecordID != snapshot.Lines[0].TranslationID) {
				t.Fatal("missing/stale draft fabricated a persisted translation")
			}
		})
	}
}

func TestTextCheckChecksTranslationAndProofIndependently(t *testing.T) {
	for _, draft := range []*string{nil, new("东惊的新校对"), new("")} {
		snapshot := savedCheckSnapshot()
		snapshot.Lines[0].ProofID, snapshot.Lines[0].Proof = 41, "东惊的校对"
		before := snapshot.Lines[0]
		expected := 2
		if draft != nil && *draft == "" {
			expected = 1
		}
		service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(_ context.Context, input TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
			if len(input.Lines) != expected || input.Lines[0].Field != CheckTranslation || input.Lines[0].RecordID != before.TranslationID || input.Lines[0].Target != before.Target {
				t.Fatalf("translation omitted: %+v", input.Lines)
			}
			findings := []TextCheckFinding{}
			for _, line := range input.Lines {
				if line.Field == CheckProof {
					text := before.Proof
					if draft != nil {
						text = *draft
					}
					if line.RecordID != 41 || line.Target != text {
						t.Fatalf("proof lost: %+v", line)
					}
				}
				findings = append(findings, TextCheckFinding{SourceID: line.SourceID, Field: line.Field, Kind: "term", Before: "东惊", After: "东京"})
			}
			return findings, ModelMetadata{}, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		request := CheckRequest{PageID: 11}
		if draft != nil {
			request.Drafts = []CheckDraft{{SourceID: before.SourceID, Proof: draft}}
		}
		report, err := service.Check(context.Background(), request)
		if err != nil || len(report.Lines) != expected || len(report.Findings) != expected {
			t.Fatalf("field findings merged: %+v, %v", report, err)
		}
		if report.Findings[0].Field != CheckTranslation || report.Findings[0].Replacement != "东京" {
			t.Fatalf("wrong translation finding: %+v", report.Findings)
		}
		if expected == 2 && (report.Findings[1].Field != CheckProof || report.Lines[1].RecordID != 41) {
			t.Fatalf("wrong proof finding: %+v", report)
		}
		if snapshot.Lines[0] != before {
			t.Fatal("check mutated saved text")
		}
	}
}
func TestTextCheckRejectsInvalidDraftsBeforeInference(t *testing.T) {
	snapshot := savedCheckSnapshot()
	id := snapshot.Lines[0].SourceID
	for _, row := range []struct {
		name   string
		drafts []CheckDraft
	}{
		{"foreign source", []CheckDraft{{SourceID: id + 1, Target: new("稿")}}},
		{"zero source", []CheckDraft{{SourceID: 0, Target: new("稿")}}},
		{"no override", []CheckDraft{{SourceID: id}}},
		{"duplicate source", []CheckDraft{{SourceID: id, Source: new("Tokyo")}, {SourceID: id, Target: new("东京")}}},
		{"oversized target", []CheckDraft{{SourceID: id, Target: new(strings.Repeat("a", MaxReferenceBytes+1))}}},
		{"oversized proof", []CheckDraft{{SourceID: id, Proof: new(strings.Repeat("a", MaxReferenceBytes+1))}}},
		{"combined bytes", []CheckDraft{{SourceID: id, Source: new(strings.Repeat("a", MaxReferenceBytes/2)), Target: new(strings.Repeat("b", MaxReferenceBytes/2+1))}}},
		{"too many drafts", make([]CheckDraft, MaxModelItems+1)},
	} {
		t.Run(row.name, func(t *testing.T) {
			service, err := NewCheckService(&checkRepository{snapshot: snapshot}, checkModel(func(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
				t.Fatal("invalid drafts reached inference")
				return nil, ModelMetadata{}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			_, err = service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: row.drafts})
			var failure *biz.Error
			if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
				t.Fatalf("invalid draft not rejected: %v", err)
			}
		})
	}
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Check(context.Background(), CheckRequest{PageID: 11, Drafts: []CheckDraft{{SourceID: id, Source: new(strings.Repeat("a", MaxReferenceBytes))}}})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatal("effective source and saved target exceeded the combined text budget")
	}
}

func TestTextCheckPrioritizesRelevantTermsBeforeGlossaryBudget(t *testing.T) {
	terms := make([]TermReference, 501)
	for i := range terms {
		terms[i] = TermReference{Source: "unrelated", Target: "无关", Type: 999}
	}
	terms = append(terms, TermReference{Source: "Tokyo", Target: "东京", Type: 999})
	kept, truncated := checkTerms(terms, []CheckLine{{Source: "Tokyo", Target: "东惊"}})
	if truncated || len(kept) != 1 || kept[0].Source != "Tokyo" || kept[0].Target != "东京" {
		t.Fatal("unrelated terms displaced the page's real terminology")
	}
	for i := range terms {
		terms[i].Source = "Tokyo"
	}
	if kept, truncated = checkTerms(terms, []CheckLine{{Source: "Tokyo"}}); !truncated || len(kept) != 500 {
		t.Fatal("glossary truncation was hidden")
	}
}

func TestTextCheckCancellationAndModelFailuresPreserveTheirBoundaries(t *testing.T) {
	for _, modelErr := range []error{context.Canceled, context.DeadlineExceeded, errors.New("synthetic provider failure")} {
		service, err := NewCheckService(&checkRepository{snapshot: savedCheckSnapshot()}, checkModel(func(context.Context, TextCheckInput) ([]TextCheckFinding, ModelMetadata, error) {
			return nil, ModelMetadata{}, modelErr
		}))
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Check(context.Background(), CheckRequest{PageID: 11})
		if !errors.Is(err, modelErr) {
			t.Fatalf("model failure lost its cause: %v", err)
		}
		var failure *biz.Error
		if errors.Is(modelErr, context.Canceled) || errors.Is(modelErr, context.DeadlineExceeded) {
			if errors.As(err, &failure) {
				t.Fatal("cancellation was wrapped as a provider/business failure")
			}
		} else if !errors.As(err, &failure) || failure.Code != biz.CodeUnavailable {
			t.Fatal("provider failure did not become unavailable")
		}
	}
	snapshot := savedCheckSnapshot()
	snapshot.Lines[0].Target = strings.Repeat("a", MaxReferenceBytes+1)
	service, err := NewCheckService(&checkRepository{snapshot: snapshot}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Check(context.Background(), CheckRequest{PageID: 11})
	var failure *biz.Error
	if !errors.As(err, &failure) || failure.Code != biz.CodeInvalid {
		t.Fatal("oversized prose was truncated or sent")
	}
}
