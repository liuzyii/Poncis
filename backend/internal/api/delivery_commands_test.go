package api

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"poncis/backend/internal/biz/iam"
)

func TestDeliveryRoutesRejectMissingPermissionBeforeBusinessCalls(t *testing.T) {
	router, repo, access, store := newExportAPI(t, iam.Account{ID: exportAPIActorID}, "")
	for _, route := range router.Routes() {
		t.Run(route.Method+route.Path, func(t *testing.T) {
			access.resource = iam.Resource{}
			id := exportAPITaskID
			if strings.HasPrefix(route.Path, "/api/projects/") {
				id = exportAPIProjectID
			} else if strings.HasPrefix(route.Path, "/api/assets/") {
				id = exportAPIAssetID
			}
			path := strings.ReplaceAll(route.Path, ":id", strconv.FormatInt(id, 10))
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(route.Method, path, nil))
			if response.Code != 403 {
				t.Fatalf("delivery route accepted missing permission: %d %s", response.Code, response.Body.String())
			}
			if access.resource != (iam.Resource{Kind: iam.ResourceProject, ID: exportAPIProjectID}) {
				t.Fatal("authorization did not resolve the actual owning project", access.resource)
			}
			if repo.transactions != 0 || repo.queued != 0 || repo.created.Task.ID != 0 || repo.removed != 0 || repo.listCalls != 0 || store.signed != 0 {
				t.Fatal("denied request reached delivery business operations")
			}
		})
	}
}
