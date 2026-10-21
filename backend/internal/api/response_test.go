package api

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
)

func TestErrorResponsesKeepCodesWithoutExposingInternalFailures(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	for _, test := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"wrapped business", fmt.Errorf("write: %w", &biz.Error{Code: biz.CodeConflict, Reason: "source_changed", Message: "Source changed"}), 409, "source_changed"},
		{"original required", &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonNoSavedOriginalText, Message: "Original text is required"}, 400, biz.ReasonNoSavedOriginalText},
		{"current credential", &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonCurrentPasswordIncorrect, Message: "Current credential rejected"}, 400, biz.ReasonCurrentPasswordIncorrect},
		{"transport", &HTTPError{Status: 429, Code: "rate_limited", Message: "Try again"}, 429, "rate_limited"},
		{"internal", errors.New("private database credentials"), 500, "internal_error"},
		{"unknown business", &biz.Error{Code: "unknown", Message: "private database credentials"}, 500, "internal_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := &API{}
			router := gin.New()
			router.GET("/failure", a.publicResponse(200, func(*gin.Context) (any, error) { return nil, test.err }))
			out := httptest.NewRecorder()
			router.ServeHTTP(out, httptest.NewRequest("GET", "/failure", nil))
			if out.Code != test.status || !strings.Contains(out.Body.String(), `"code":"`+test.code+`"`) || strings.Contains(out.Body.String(), "private") {
				t.Fatalf("unsafe or incorrect error response: %d %s", out.Code, out.Body)
			}
		})
	}
}

func TestPanicRecoveryReturnsSafeResponseAndSingleSafeLog(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	var ginLogs bytes.Buffer
	previousErrorWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &ginLogs
	t.Cleanup(func() { gin.DefaultErrorWriter = previousErrorWriter })

	const (
		panicSecret  = "secret-panic-marker"
		cookieSecret = "secret-cookie-marker"
		authSecret   = "secret-authorization-marker"
		bodySecret   = "secret-body-marker"
		querySecret  = "secret-query-marker"
	)
	router := gin.New()
	router.Use(recovery())
	router.POST("/panic", func(*gin.Context) { panic(errors.New(panicSecret)) })
	request := httptest.NewRequest(http.MethodPost, "/panic?token="+querySecret, strings.NewReader(bodySecret))
	request.Header.Set("Cookie", "session="+cookieSecret)
	request.Header.Set("Authorization", "Bearer "+authSecret)
	out := httptest.NewRecorder()
	router.ServeHTTP(out, request)

	if out.Code != 500 || out.Body.String() != `{"error":{"code":"internal_error","message":"Internal server error"}}` {
		t.Fatalf("unsafe or incorrect panic response: %d %s", out.Code, out.Body)
	}
	record := strings.TrimSuffix(logs.String(), "\n")
	if strings.Contains(record, "\n") || strings.Count(record, "HTTP handler panic") != 1 {
		t.Fatalf("panic must produce exactly one log record: %q", logs.String())
	}
	for _, field := range []string{"HTTP handler panic", "method=POST", "path=/panic", "panic_type=*errors.errorString", "stack="} {
		if !strings.Contains(record, field) {
			t.Fatalf("panic log is missing %q: %s", field, record)
		}
	}
	for _, secret := range []string{panicSecret, cookieSecret, authSecret, bodySecret, querySecret} {
		if strings.Contains(record, secret) || strings.Contains(out.Body.String(), secret) {
			t.Fatalf("panic handling leaked %q: %s", secret, record)
		}
	}
	if ginLogs.Len() != 0 {
		t.Fatalf("Gin bypass log was written: %s", ginLogs.String())
	}

	t.Run("broken connection keeps abort without 500", func(t *testing.T) {
		logs.Reset()
		ginLogs.Reset()
		router := gin.New()
		router.Use(recovery())
		router.GET("/abort", func(*gin.Context) { panic(http.ErrAbortHandler) })
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/abort", nil))
		if out.Code != 200 || out.Body.Len() != 0 {
			t.Fatalf("broken connection wrote a response: %d %s", out.Code, out.Body)
		}
		if logs.Len() != 0 {
			t.Fatalf("broken connection was logged: %s", logs.String())
		}
	})
}

func TestPageResponseUsesEmptyArrayAndStopsOnInvalidLimit(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	a := &API{}
	router := gin.New()
	calls := 0
	router.GET("/page", a.publicResponse(200, func(c *gin.Context) (any, error) {
		return pageResponse(c, func(biz.Page) (biz.PageResult[int64], error) {
			calls++
			return biz.PageResult[int64]{}, nil
		}, func(id int64) string { return fmt.Sprint(id) })
	}))
	request := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	if out := request("/page"); out.Code != 200 || out.Body.String() != "[]" || calls != 1 {
		t.Fatalf("empty collection contract: %d %s", out.Code, out.Body)
	}
	for _, limit := range []string{"0", "-1", "501", "not-a-number"} {
		if out := request("/page?limit=" + limit); out.Code != 400 || calls != 1 {
			t.Fatalf("invalid limit reached reader: %s, %d", limit, out.Code)
		}
	}
}
