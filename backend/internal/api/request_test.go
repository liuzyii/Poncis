package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"poncis/backend/internal/biz/editing"

	"github.com/gin-gonic/gin"
)

func TestRequestDecoderRequiresOneJSONObject(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	a := &API{}
	router := gin.New()
	accepted := 0
	router.POST("/request", a.publicResponse(200, func(c *gin.Context) (any, error) {
		value, err := decode[struct {
			Name string `json:"name"`
		}](c)
		if err != nil {
			return nil, err
		}
		accepted++
		return value, nil
	}))
	for _, body := range []string{"null", "[]", `"text"`, "true", "1", "", `{"unknown":true}`, `{} {}`, "{} null"} {
		t.Run(body, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/request", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != 400 || accepted != 0 {
				t.Fatal("non-object or invalid request reached the command", response.Code, response.Body.String(), accepted)
			}
		})
	}
	for _, body := range []string{"{}", `{"name":"粉本"}` + " \n"} {
		request := httptest.NewRequest("POST", "/request", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatal("valid single object rejected", response.Code, response.Body.String())
		}
	}
	if accepted != 2 {
		t.Fatal("valid request did not reach the command once", accepted)
	}
}

func TestRequestDecoderAcceptsEscapedSupplementaryBodyAtCharacterLimit(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	// JSON permits an escaped surrogate pair for one Unicode character.
	body := `{"content":"` + strings.Repeat(`\ud842\udfb7`, editing.MaxBodyCharacters) + `"}`
	c.Request = httptest.NewRequest("POST", "/request", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	value, err := decode[struct {
		Content string `json:"content"`
	}](c)
	if err != nil || value.Content != strings.Repeat("𠮷", editing.MaxBodyCharacters) {
		t.Fatalf("transport narrowed the body character limit: %v", err)
	}
}

func TestSecurityRejectsAmbiguousOrMalformedQueryParameters(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	a := &API{}
	router := gin.New()
	accepted := 0
	router.GET("/query", a.security(), a.publicResponse(200, func(*gin.Context) (any, error) {
		accepted++
		return nil, nil
	}))
	for _, query := range []string{
		"limit=1&limit=2", "after=1&after=2", "expected_version=1&expected_version=2",
		"variant=original&variant=thumbnail", "team_id=1&team_id=2", "after=1;after=2", "limit=%ZZ",
	} {
		t.Run(query, func(t *testing.T) {
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest("GET", "/query?"+query, nil))
			if response.Code != 400 || accepted != 0 {
				t.Fatal("ambiguous/malformed query silently selected a value or default page", response.Code, accepted)
			}
		})
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("GET", "/query?after=encoded%7Ccursor&limit=1&team_id=9007199254740993", nil))
	if response.Code != 200 || accepted != 1 {
		t.Fatal("valid opaque cursor or numeric scope rejected", response.Code, accepted)
	}
}
