package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

func TestPageSaveDeletionRequiresSourceEditingPermission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		permissions []string
		allowed     bool
	}{
		{"reader", []string{iam.ReadPage}, false},
		{"translator", []string{iam.ReadPage, iam.EditTranslation}, false},
		{"proofreader", []string{iam.ReadPage, iam.Select}, false},
		{"source editor", []string{iam.ReadPage, iam.EditSource}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := &authorizationRepository{permissions: tc.permissions}
			access, err := iam.NewAccessService(repository)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access}}
			request, err := http.NewRequest(http.MethodPost, "/projects/43/edits", strings.NewReader(`{"pages":[{"page_id":"11","entries":[{"source_id":"9007199254740993","delete":true}]}]}`))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			c := &gin.Context{Request: request, Params: gin.Params{{Key: "id", Value: "43"}}}
			c.Set("actor", iam.Account{ID: 7})
			err = a.authorizeSave(c)
			if !tc.allowed {
				var denied *biz.Error
				if !errors.As(err, &denied) || denied.Code != biz.CodeForbidden {
					t.Fatalf("deletion bypassed source editing permission: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			entry := c.MustGet("saveEdits").(saveEditsRequest).Pages[0].Entries[0]
			if !entry.Delete || entry.SourceID != 9007199254740993 {
				t.Fatal("deletion lost its exact source identity", entry)
			}
		})
	}
}
