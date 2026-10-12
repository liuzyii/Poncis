package llm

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
)

// Explicit opt-in only: these four tiny synthetic examples call the configured development model.
// They never read user credentials, source backups, database rows or production storage.
func TestLiveAutomationProvider(t *testing.T) {
	if os.Getenv("PONCIS_LLM_LIVE_TEST") != "1" {
		t.Skip("explicit live provider opt-in required")
	}
	client, err := NewClient(Config{LLMBaseURL: os.Getenv("LLM_API_BASE_URL"), LLMKey: os.Getenv("LLM_API_KEY"), LLMModel: os.Getenv("LLM_MODEL")})
	if err != nil || client == nil {
		t.Fatal("development provider unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	t.Run("terminology and typo", func(t *testing.T) {
		findings, meta, err := client.CheckText(ctx, automation.TextCheckInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Lines: []automation.CheckLine{{SourceID: 17, Source: "今日は東京で食事をします。天気がいいです。", Target: "今天在东经吃饭，天气很睛朗。"}}, Terms: []automation.TermReference{{Source: "東京", Target: "东京"}}})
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
		out, _, err := client.GenerateTranslations(ctx, automation.TranslationInput{SourceLanguage: "ja", TargetLanguage: "zh-CN", Sources: []automation.ProviderSource{{ID: 18, Content: "東京に行きましょう。"}}, Terms: []automation.TermReference{{Source: "東京", Target: "东京"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 1 || out.Items[0].SourceID == nil || *out.Items[0].SourceID != 18 || !strings.Contains(out.Items[0].Translation, "东京") {
			t.Fatal("unusable translation", out)
		}
	})
	t.Run("term extraction", func(t *testing.T) {
		in := automation.TermExtractionInput{Pairs: []automation.TermPair{{SourceID: 19, Source: "エルマはトールの友達です。", Target: "艾露玛是托尔的朋友。"}}}
		out, _, err := client.ExtractTerms(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		valid, _, err := automation.ValidateProposedTerms(out, in.Pairs)
		if err != nil || len(valid) == 0 {
			t.Fatal("no usable named entities", out, err)
		}
	})
	t.Run("image transcription and marker", func(t *testing.T) {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, liveHelloPage()); err != nil {
			t.Fatal(err)
		}
		out, _, err := client.AnalyzePage(ctx, automation.PageAnalysisInput{Image: encoded.Bytes(), ContentType: "image/png", SourceLanguage: "en", InitialPage: true, Mode: "both"})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Items) != 1 {
			t.Fatal("unusable transcription", out)
		}
		v := out.Items[0]
		if v.Content == nil || !strings.Contains(strings.ToUpper(*v.Content), "HELLO") || v.X == nil || v.Y == nil || *v.X < 0 || *v.X > 1 || *v.Y < 0 || *v.Y > 1 {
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
