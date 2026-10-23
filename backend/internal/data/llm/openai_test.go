package llm

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"poncis/backend/internal/biz/automation"
)

// A failed provider attempt must return to the business workflow. Otherwise its
// three-attempt budget could secretly multiply into nine paid requests.
func TestRecognitionReturnsOneAttemptWithClassifiedFailure(t *testing.T) {
	for _, tc := range []struct {
		name      string
		status    int
		body      string
		retryable bool
		invalid   bool
	}{
		{name: "bad request", status: 400},
		{name: "credentials", status: 401},
		{name: "permission", status: 403},
		{name: "unknown model", status: 404},
		{name: "request timeout", status: 408, retryable: true},
		{name: "rate limited", status: 429, retryable: true},
		{name: "server interrupted", status: 500, retryable: true},
		{name: "unsupported endpoint", status: 501},
		{name: "gateway", status: 502, retryable: true},
		{name: "unavailable", status: 503, retryable: true},
		{name: "gateway timeout", status: 504, retryable: true},
		{name: "truncated envelope", status: 200, body: `{"status":`, invalid: true},
		{name: "missing text", status: 200, body: `{"status":"completed","output":[]}`, invalid: true},
		{name: "truncated answer", status: 200, body: envelopeJSON(`{"items":[`), invalid: true},
		{name: "missing array", status: 200, body: envelopeJSON(`{}`), invalid: true},
		{name: "refusal", status: 200, body: `{"status":"completed","output":[{"type":"message","status":"completed","role":"assistant","content":[{"type":"refusal"}]}]}`},
		{name: "filtered", status: 200, body: `{"status":"incomplete","incomplete_details":{"reason":"content_filter"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("X-Request-Id", "single-attempt")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := &OpenAIClient{BaseURL: server.URL, Model: "isolated", HTTP: server.Client()}
			_, meta, err := client.AnalyzePage(context.Background(), automation.PageAnalysisInput{})
			var temporary *automation.RetryableModelError
			if err == nil || errors.As(err, &temporary) != tc.retryable || errors.Is(err, automation.ErrInvalidModelOutput) != tc.invalid {
				t.Fatalf("wrong retry classification: %v", err)
			}
			if calls.Load() != 1 || meta.Attempts != 1 || meta.RequestID != "single-attempt" {
				t.Fatalf("provider failure retried or lost attempt metadata: calls=%d meta=%+v", calls.Load(), meta)
			}
		})
	}
}

func envelopeJSON(answer string) string {
	data, _ := json.Marshal(providerEnvelope("completed", answer))
	return string(data)
}

func TestRecognitionCorrectionRetainsFullOriginalInput(t *testing.T) {
	image := recognitionImage(t, 40, 70)
	input := automation.PageAnalysisInput{
		Image: image, ContentType: "image/png", SourceLanguage: "ja",
		Sources: []automation.ProviderSource{{ID: 7, Content: "", Order: 1, X: new(0.2), Y: new(0.3), PositionType: new("inside")}},
	}
	var references []recognitionReference
	var images []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []struct {
				Content []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					ImageURL string `json:"image_url"`
				} `json:"content"`
			} `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Input) != 1 || len(body.Input[0].Content) != 2 {
			t.Error("correction lost its reference or full image", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var reference recognitionReference
		if err := json.Unmarshal([]byte(body.Input[0].Content[0].Text), &reference); err != nil {
			t.Error(err)
		}
		references = append(references, reference)
		images = append(images, body.Input[0].Content[1].ImageURL)
		answer := `{"items":[`
		if len(references) == 2 {
			answer = `{"existing":[{"source_id":"7","content":"原文","position":null}],"discovered":[]}`
		}
		_ = json.NewEncoder(w).Encode(providerEnvelope("completed", answer))
	}))
	defer server.Close()
	client := &OpenAIClient{BaseURL: server.URL, Model: "isolated", HTTP: server.Client()}
	if _, meta, err := client.AnalyzePage(context.Background(), input); !errors.Is(err, automation.ErrInvalidModelOutput) || meta.Attempts != 1 || len(references) != 1 {
		t.Fatal("invalid answer must return control after one request", meta, err)
	}
	input.Correction = "original_text: source_id=7 requires recognized text; return the complete page."
	result, meta, err := client.AnalyzePage(context.Background(), input)
	if err != nil || meta.Attempts != 1 || len(result.Items) != 1 || len(references) != 2 {
		t.Fatal("explicit corrected attempt failed", result, meta, err)
	}
	if references[0].Correction != "" || references[1].Correction != input.Correction || !reflect.DeepEqual(references[0].Items, references[1].Items) {
		t.Fatal("correction replaced the original sources or was not delivered", references)
	}
	expectedImage := "data:image/png;base64," + base64.StdEncoding.EncodeToString(image)
	if images[0] != expectedImage || images[1] != expectedImage || input.Sources[0].Content != "" {
		t.Fatal("corrected attempt resized, omitted, or mutated the full input")
	}
}

func TestTransportRetryClassificationPreservesCancellation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cause     error
		retryable bool
	}{
		{"reset", syscall.ECONNRESET, true},
		{"truncated body", io.ErrUnexpectedEOF, true},
		{"cancelled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
		{"certificate", x509.UnknownAuthorityError{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyTransportFailure(context.Background(), "transport", tc.cause)
			var temporary *automation.RetryableModelError
			if errors.As(err, &temporary) != tc.retryable || !errors.Is(err, tc.cause) {
				t.Fatal("retry classification lost cause or retried a permanent failure", err)
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	var temporary *automation.RetryableModelError
	if err := classifyTransportFailure(ctx, "transport", syscall.ECONNRESET); errors.As(err, &temporary) {
		t.Fatal("expired overall deadline still allowed a retry", err)
	}
}
