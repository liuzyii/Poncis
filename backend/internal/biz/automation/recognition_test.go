package automation

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"poncis/backend/internal/biz/editing"
)

func recognitionOriginal(text string) OriginalRecognition {
	return OriginalRecognition{Content: text, X: new(0.2), Y: new(0.3), PositionType: new("inside")}
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func TestRecognitionAssignsNewKeysAndReadingOrder(t *testing.T) {
	answer := PageRecognition{Items: []OriginalRecognition{
		recognitionOriginal(" 読めた\n原文 "),
		{Content: "second", X: new(0.123456), Y: new(0.654321), PositionType: new("outside")},
	}}
	result, err := assembleRecognition(answer)
	if err != nil || len(result.Items) != 2 {
		t.Fatal("initialization rejected", result, err)
	}
	for i, item := range result.Items {
		if deref(item.Content) != answer.Items[i].Content || *item.Order != int64(i+1) || item.SourceID != nil {
			t.Fatal("application sequence or text changed", result)
		}
	}
	if result.Items[0].ItemKey != "new:0" || result.Items[1].ItemKey != "new:1" || *result.Items[1].X != 0.1235 || *result.Items[1].Y != 0.6543 || *answer.Items[1].X != 0.123456 {
		t.Fatal("generated keys, rounded positions or immutable input changed", result, answer)
	}
}

func TestRecognitionRejectsInvalidTaskContentWithoutPartialResult(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*PageRecognition)
	}{
		{"blank content", func(a *PageRecognition) { a.Items[1].Content = " \n　" }},
		{"missing x", func(a *PageRecognition) { a.Items[1].X = nil }},
		{"missing y", func(a *PageRecognition) { a.Items[1].Y = nil }},
		{"missing position", func(a *PageRecognition) { a.Items[1].PositionType = nil }},
		{"invalid x", func(a *PageRecognition) { a.Items[1].X = new(-0.1) }},
		{"invalid y before rounding", func(a *PageRecognition) { a.Items[1].Y = new(1.00004) }},
		{"nan x", func(a *PageRecognition) { a.Items[1].X = new(math.NaN()) }},
		{"infinite y", func(a *PageRecognition) { a.Items[1].Y = new(math.Inf(1)) }},
		{"invalid position", func(a *PageRecognition) { a.Items[1].PositionType = new("other") }},
		{"too many entries", func(a *PageRecognition) { a.Items = make([]OriginalRecognition, MaxModelItems+1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := PageRecognition{Items: []OriginalRecognition{recognitionOriginal("private original"), recognitionOriginal("second")}}
			tc.change(&answer)
			result, err := assembleRecognition(answer)
			if !errors.Is(err, ErrInvalidModelOutput) || len(result.Items) != 0 || strings.Contains(err.Error(), "private original") {
				t.Fatal("invalid content was partially accepted or exposed", result, err)
			}
		})
	}
}

func TestRecognitionHandlesTextFreePage(t *testing.T) {
	result, err := assembleRecognition(PageRecognition{})
	if err != nil || result.Items == nil || len(result.Items) != 0 {
		t.Fatal("text-free page rejected", result, err)
	}
}

func TestRecognitionBodyLimitPreservesUnicodeAndWhitespace(t *testing.T) {
	for _, character := range []string{"a", "文", "𠮷"} {
		for _, extra := range []string{"", character} {
			text := " " + strings.Repeat(character, editing.MaxBodyCharacters-4) + "\r\n " + extra
			original := recognitionOriginal(text)
			before := original
			result, err := assembleRecognition(PageRecognition{Items: []OriginalRecognition{original}})
			if (err == nil) != (extra == "") || !reflect.DeepEqual(original, before) {
				t.Fatal("character count or immutable input contract changed", err)
			}
			if err == nil && deref(result.Items[0].Content) != text {
				t.Fatal("recognition text was normalized")
			}
		}
	}
}
