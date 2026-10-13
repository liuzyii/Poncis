package api

import (
	"errors"
	"fmt"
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
		{"request reused", &biz.Error{Code: biz.CodeConflict, Reason: biz.ReasonRequestKeyReused, Message: "Different input"}, 409, biz.ReasonRequestKeyReused},
		{"current credential", &biz.Error{Code: biz.CodeInvalid, Reason: biz.ReasonCurrentPasswordIncorrect, Message: "Current credential rejected"}, 400, biz.ReasonCurrentPasswordIncorrect},
		{"transport", &HTTPError{Status: 429, Code: "rate_limited", Message: "Try again"}, 429, "rate_limited"},
		{"internal", errors.New("private database credentials"), 500, "internal_error"},
		{"unknown business", &biz.Error{Code: "unknown", Message: "private database credentials"}, 500, "internal_error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := &API{}
			router := gin.New()
			router.GET("/failure", a.respond(200, func(*gin.Context) (any, error) { return nil, test.err }))
			out := httptest.NewRecorder()
			router.ServeHTTP(out, httptest.NewRequest("GET", "/failure", nil))
			if out.Code != test.status || !strings.Contains(out.Body.String(), `"code":"`+test.code+`"`) || strings.Contains(out.Body.String(), "private") {
				t.Fatalf("unsafe or incorrect error response: %d %s", out.Code, out.Body)
			}
		})
	}
}

func TestPageResponseUsesEmptyArrayAndStopsOnInvalidLimit(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	a := &API{}
	router := gin.New()
	calls := 0
	router.GET("/page", a.respond(200, func(c *gin.Context) (any, error) {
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
