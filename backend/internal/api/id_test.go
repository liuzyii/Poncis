package api

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
)

func TestNumericIDsKeepExactTransportAndRejectInvalidScopes(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const id int64 = 9007199254740993
	text := strconv.FormatInt(id, 10)
	idCopy := id
	a := &API{}
	router := gin.New()
	calls := 0
	router.GET("/objects/:id", a.security(), a.publicResponse(200, func(c *gin.Context) (any, error) {
		calls++
		return struct {
			ID       int64    `json:"id,string"`
			ParentID *int64   `json:"parent_id,string"`
			TaskIDs  []string `json:"task_ids"`
		}{requestID(c.Param("id")), &idCopy, wireIDs([]int64{id})}, nil
	}))
	router.GET("/page", a.security(), a.publicResponse(200, func(c *gin.Context) (any, error) {
		return pageResponse(c, func(p biz.Page) (biz.PageResult[int], error) {
			return biz.PageResult[int]{Items: []int{1}, NextCursor: p.After}, nil
		}, func(value int) int { return value })
	}))
	request := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		return out
	}
	out := request("/objects/" + text + "?team_id=" + text)
	var response struct {
		ID, ParentID string
		TaskIDs      []string `json:"task_ids"`
	}
	var body map[string]json.RawMessage
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &body) != nil {
		t.Fatal("ID request failed", out.Code, out.Body.String())
	}
	_ = json.Unmarshal(body["id"], &response.ID)
	_ = json.Unmarshal(body["parent_id"], &response.ParentID)
	_ = json.Unmarshal(body["task_ids"], &response.TaskIDs)
	if response.ID != text || response.ParentID != text || len(response.TaskIDs) != 1 || response.TaskIDs[0] != text {
		t.Fatal("ID precision or string contract changed", out.Body.String())
	}
	for _, bad := range []string{"0", "-1", "+1", "01", "9223372036854775808", "garbage"} {
		before := calls
		if out := request("/objects/" + text + "?team_id=" + bad); out.Code != 400 || calls != before {
			t.Fatal("invalid scope reached handler", bad, out.Code)
		}
		if out := request("/page?after=" + bad); out.Code != 400 {
			t.Fatal("invalid cursor became first page", bad, out.Code)
		}
	}
	if out := request("/page?after=" + text); out.Code != 200 || out.Header().Get("X-Next-Cursor") != text {
		t.Fatal("cursor lost precision", out.Code)
	}
}
