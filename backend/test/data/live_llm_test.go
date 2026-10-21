package data_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/conf"
	"poncis/backend/internal/data/llm"
)

// Explicit opt-in only: these tiny synthetic examples call the configured development model.
// They never read user credentials, source backups, database rows or production storage.
func TestLiveAutomationProvider(t *testing.T) {
	if os.Getenv("PONCIS_LLM_LIVE_TEST") != "1" {
		t.Skip("explicit live provider opt-in required")
	}
	cfg, err := conf.Load()
	if err != nil {
		t.Fatal("invalid development configuration", err)
	}
	client, err := llm.NewClient(llm.Config{ReasoningEffort: cfg.LLMReasoningEffort, ConnectTimeout: cfg.LLMConnectTimeout, LLMBaseURL: cfg.LLMBaseURL, LLMKey: cfg.LLMKey, LLMModel: cfg.LLMModel})
	if err != nil || client == nil {
		t.Fatal("development provider unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	t.Run("terminology and typo", func(t *testing.T) {
		findings, meta, err := client.CheckText(ctx, automation.TextCheckInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Lines: []automation.CheckLine{{SourceID: 17, Source: "今日は東京で食事をします。天気がいいです。", Target: "今天在东经吃饭，天气很睛朗。"}}, Terms: []automation.TermReference{{Source: "東京", Target: "东京", Type: 999}}})
		if err != nil {
			t.Fatal(err)
		}
		foundTerm, foundTypo := false, false
		for _, f := range findings {
			if f.SourceID != 17 || !strings.Contains("今天在东经吃饭，天气很睛朗。", f.Before) {
				t.Fatal("unusable finding", f)
			}
			foundTerm = foundTerm || f.Kind == "term"
			foundTypo = foundTypo || f.Kind == "typo"
		}
		if !foundTerm || !foundTypo || meta.Usage == nil {
			t.Fatal("expected clear term and typo findings", findings)
		}
	})
	t.Run("translation with glossary", func(t *testing.T) {
		out, _, err := client.GenerateTranslations(ctx, automation.TranslationInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Sources: []automation.ProviderSource{{ID: 18, Content: "東京に行きましょう。"}}, Terms: []automation.TermReference{{Source: "東京", Target: "东京", Type: 999}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 1 || out.Items[0].SourceID == nil || *out.Items[0].SourceID != 18 || !strings.Contains(out.Items[0].Translation, "东京") {
			t.Fatal("unusable translation", out)
		}
	})
	t.Run("contextual wrong word", func(t *testing.T) {
		lines := []automation.CheckLine{
			{SourceID: 25, Source: "負けたくない……", Target: "我不想数……"},
			{SourceID: 26, Source: "数えたくない……", Target: "我不想数……"},
		}
		findings, _, err := client.CheckText(ctx, automation.TextCheckInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Lines: lines})
		if err != nil {
			t.Fatal(err)
		}
		corrected := false
		for _, finding := range findings {
			if finding.SourceID == 26 {
				t.Fatal("valid counting translation was changed", finding)
			}
			if finding.SourceID == 25 && finding.Kind == "typo" && strings.Contains(lines[0].Target, finding.Before) && strings.Replace(lines[0].Target, finding.Before, finding.After, 1) == "我不想输……" {
				corrected = true
			}
		}
		if !corrected {
			t.Fatal("clear source-supported wrong-character correction was missed", findings)
		}
	})
	t.Run("term extraction", func(t *testing.T) {
		in := automation.TermExtractionInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Pairs: []automation.TermPair{{Source: "エルマはトールの友達です。", Target: "艾露玛是托尔的朋友。"}}}
		out, _, err := client.ExtractTerms(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		valid, err := automation.ValidateProposedTerms(out, in)
		if err != nil || len(valid.Proposals) == 0 {
			t.Fatal("no usable named entities", out, err)
		}
	})
	t.Run("semantic terminology with descriptions", func(t *testing.T) {
		in := automation.TermExtractionInput{
			SourceLanguage: "ja", TargetLanguage: "zh-CN",
			Pairs: []automation.TermPair{
				{Source: "東条浅草は主人公の男子の同級生で、運動が得意だ。", Target: "东条浅草是主角的男同学，擅长体育。"},
				{Source: "その同級生の浅草は大食いでもある。", Target: "那个同学浅川还是个大胃王。"},
				{Source: "白石夏海は主人公の姉で、医師として働いている。", Target: "白石夏海是主角的姐姐，是一名医生。"},
			},
			Existing: automation.TermBankSnapshot{Terms: []automation.TermReference{
				{Source: "東条浅草", Target: "东条浅草", Tip: "主角的男同学，擅长体育", Type: 1},
			}},
		}
		out, meta, err := client.ExtractTerms(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		valid, err := automation.ValidateProposedTerms(out, in)
		if err != nil {
			t.Fatal("unusable terminology response", out, err)
		}
		identifyingTip := false
		for _, proposal := range valid.Proposals {
			if strings.Contains(proposal.Source, "浅草") {
				t.Fatal("known person's alias became another formal-term proposal", proposal, out)
			}
			if proposal.Source == "白石夏海" {
				if proposal.Type != 1 {
					t.Fatal("new character was not classified as a person", proposal)
				}
				for _, identity := range []string{"姐姐", "姊", "医生", "醫師"} {
					identifyingTip = identifyingTip || strings.Contains(proposal.Tip, identity)
				}
			}
		}
		t.Logf("new terms=%d, excluded existing=%d, filtered=%d", len(valid.Proposals), valid.Existed, valid.Filtered)
		if !identifyingTip || meta.Usage == nil || in.Existing.Terms[0].Target != "东条浅草" {
			t.Fatal("new terminology lost its source-supported description or changed the saved glossary", out, valid, meta)
		}
	})
	t.Run("image transcription and marker", func(t *testing.T) {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, liveHelloPage()); err != nil {
			t.Fatal(err)
		}
		out, _, err := client.AnalyzePage(ctx, automation.PageAnalysisInput{Image: encoded.Bytes(), ContentType: "image/png", SourceLanguage: "en", Mode: "text"})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 1 {
			t.Fatal("unusable transcription", out)
		}
		v := out.Items[0]
		if v.SourceID != nil || v.Order == nil || *v.Order != 1 || v.Content == nil || !strings.Contains(strings.ToUpper(*v.Content), "HELLO") || v.X == nil || v.Y == nil || *v.X < 0 || *v.X > 1 || *v.Y < 0 || *v.Y > 1 {
			t.Fatal("unusable transcription/marker", out)
		}
	})
}

func liveHelloPage() image.Image {
	page := image.NewRGBA(image.Rect(0, 0, 360, 160))
	draw.Draw(page, page.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	glyphs := map[rune][]string{'H': {"10001", "10001", "10001", "11111", "10001", "10001", "10001"}, 'E': {"11111", "10000", "10000", "11110", "10000", "10000", "11111"}, 'L': {"10000", "10000", "10000", "10000", "10000", "10000", "11111"}, 'O': {"01110", "10001", "10001", "10001", "10001", "10001", "01110"}}
	for i, letter := range "HELLO" {
		for y, row := range glyphs[letter] {
			for x, value := range row {
				if value == '1' {
					rect := image.Rect(34+i*60+x*9, 45+y*9, 34+i*60+(x+1)*9, 45+(y+1)*9)
					draw.Draw(page, rect, image.NewUniform(color.Black), image.Point{}, draw.Src)
				}
			}
		}
	}
	return page
}
