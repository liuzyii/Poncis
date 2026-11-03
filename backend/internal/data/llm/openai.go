package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/automation"
	"poncis/backend/internal/biz/editing"
	"slices"
	"strconv"
	"strings"
)

type OpenAIClient struct {
	BaseURL             string
	Key                 string
	Model               string
	AutomationConfigDir string
	HTTP                *http.Client
}

// NewClient builds the provider from configuration. An unconfigured provider answers with no client at
// all, so the model stays optional.
func NewClient(c Config) (*OpenAIClient, error) {
	if c.LLMBaseURL == "" && c.LLMKey == "" && c.LLMModel == "" {
		return nil, nil
	}
	u, e := url.Parse(c.LLMBaseURL)
	if e != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "LLM_API_BASE_URL must use HTTPS (localhost HTTP is allowed for testing)"}
	}
	if c.LLMKey == "" || c.LLMModel == "" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "LLM configuration incomplete"}
	}
	if c.ConnectTimeout <= 0 {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "LLM connection timeout must be positive"}
	}
	if strings.TrimSpace(c.AutomationConfigDir) == "" {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "AUTOMATION_CONFIG_DIR is required"}
	}
	directory, err := filepath.Abs(c.AutomationConfigDir)
	if err != nil {
		return nil, err
	}
	for _, service := range taskServices {
		if _, err := readTaskConfig(directory, service); err != nil {
			return nil, err
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: c.ConnectTimeout}).DialContext
	transport.TLSHandshakeTimeout = c.ConnectTimeout
	// Response generation and body transfer are governed by the caller's context.
	return &OpenAIClient{BaseURL: strings.TrimSuffix(c.LLMBaseURL, "/"), Key: c.LLMKey, Model: c.LLMModel, AutomationConfigDir: directory, HTTP: &http.Client{Transport: transport}}, nil
}

type modelSource struct {
	ID           string   `json:"id"`
	Content      string   `json:"content"`
	Order        int64    `json:"order"`
	X            *float64 `json:"x,omitempty"`
	Y            *float64 `json:"y,omitempty"`
	PositionType *string  `json:"position_type,omitempty"`
}

type modelReference struct {
	SourceLanguage string                         `json:"source_language"`
	TargetLanguage string                         `json:"target_language"`
	Sources        []modelSource                  `json:"sources"`
	Terms          []automation.TermReference     `json:"terms"`
	Context        *automation.TranslationContext `json:"context,omitempty"`
}

// serializeReference builds the reference the provider receives; the thin provider source is the only
// shape that crosses this boundary.
func serializeReference(in automation.TranslationInput) ([]byte, error) {
	reference := modelReference{SourceLanguage: in.SourceLanguage, TargetLanguage: in.TargetLanguage, Context: in.Context, Sources: []modelSource{}, Terms: append([]automation.TermReference{}, in.Terms...)}
	if in.Context != nil {
		context := *in.Context
		roundPage := func(page *automation.PageContext) {
			page.Sources = slices.Clone(page.Sources)
			for i := range page.Sources {
				page.Sources[i].X = editing.RoundSourceCoordinatePointer(page.Sources[i].X)
				page.Sources[i].Y = editing.RoundSourceCoordinatePointer(page.Sources[i].Y)
			}
		}
		roundPage(&context.CurrentPage)
		context.AdjacentPages = slices.Clone(context.AdjacentPages)
		for i := range context.AdjacentPages {
			roundPage(&context.AdjacentPages[i])
		}
		reference.Context = &context
	}
	for _, source := range in.Sources {
		reference.Sources = append(reference.Sources, modelSource{
			ID: strconv.FormatInt(source.ID, 10), Content: source.Content, Order: source.Order,
			X: editing.RoundSourceCoordinatePointer(source.X), Y: editing.RoundSourceCoordinatePointer(source.Y),
			PositionType: source.PositionType,
		})
	}
	return marshalReference(reference)
}

func marshalReference(reference any) ([]byte, error) {
	raw, err := json.Marshal(reference)
	if err == nil && len(raw) > automation.MaxReferenceBytes {
		return nil, &biz.Error{Code: biz.CodeInvalid, Message: "Page has too much text for one prefill request"}
	}
	return raw, err
}

func (c *OpenAIClient) GenerateTranslations(ctx context.Context, in automation.TranslationInput) (automation.ModelResult, automation.ModelMetadata, error) {
	meta := automation.ModelMetadata{Model: c.Model}
	info, e := serializeReference(in)
	if e != nil {
		return automation.ModelResult{}, meta, e
	}
	content := []any{map[string]string{"type": "input_text", "text": string(info)}}
	if len(in.Image) > 0 {
		content = append(content, map[string]string{"type": "input_image", "image_url": "data:" + in.ContentType + ";base64," + base64.StdEncoding.EncodeToString(in.Image), "detail": "high"})
	}
	// Translation retains its independent, saved-source-only wire contract.
	spec := completionSpec{service: translationService, outputSchema: pageOutputSchema(in.Sources)}
	var translations struct {
		Items *[]struct {
			ItemKey     string  `json:"item_key"`
			SourceID    *string `json:"source_id"`
			Translation string  `json:"translation"`
		} `json:"items"`
	}
	var result automation.ModelResult
	if meta, e = c.completeJSON(ctx, spec, content, &translations); e != nil {
		return result, meta, e
	}
	if translations.Items == nil {
		return result, meta, recognitionError("requires an items array")
	}
	result.Items = make([]automation.Item, 0, len(*translations.Items))
	for _, item := range *translations.Items {
		id, err := parseSourceReference(item.SourceID, false)
		if err != nil {
			return automation.ModelResult{}, meta, err
		}
		result.Items = append(result.Items, automation.Item{ItemKey: item.ItemKey, SourceID: id, Translation: item.Translation})
	}
	return result, meta, nil
}

func parseSourceReference(reference *string, allowNew bool) (*int64, error) {
	if reference == nil {
		return nil, recognitionError("entry requires a source reference")
	}
	if allowNew && *reference == "" {
		return nil, nil
	}
	id, err := strconv.ParseInt(*reference, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != *reference {
		return nil, recognitionError("entry requires a canonical positive source ID")
	}
	return new(id), nil
}

func recognitionError(message string) error {
	return fmt.Errorf("%w: %s", automation.ErrInvalidModelOutput, message)
}
