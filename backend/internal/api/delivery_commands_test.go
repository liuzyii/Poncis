package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz/delivery"
	"poncis/backend/internal/biz/iam"
	"poncis/backend/internal/biz/tasks"
)

type deliveryRead struct {
	delivery.AssetRepository
	delivery.ExportRepository
	value  delivery.Asset
	record delivery.ExportRecord
}

func (r *deliveryRead) Asset(context.Context, int64) (delivery.Asset, error) { return r.value, nil }
func (r *deliveryRead) Export(context.Context, int64) (delivery.ExportRecord, error) {
	return r.record, nil
}

func TestCompleteDeliveryEntryAndPublicProtocol(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	const id int64 = 810167527
	const projectID int64 = 826945146
	fixture := &deliveryRead{value: delivery.Asset{ID: id, ProjectID: projectID, Purpose: "source_image", Location: delivery.ObjectRef{Path: "private-source-path"}}, record: delivery.ExportRecord{Task: delivery.ExportTask{Base: tasks.Base{ID: id, ProjectID: projectID, Status: "queued"}}, Snapshot: delivery.Snapshot{Pages: []delivery.ExportPage{{ObjectRef: &delivery.ObjectRef{Path: "private-source-path"}}}, Output: &delivery.ObjectRef{Path: "private-output-path"}, Warnings: []delivery.Warning{}}}}
	assets, err := delivery.NewAssetService(fixture, nil, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(fixture, nil, unusedExportBuffer, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		method     string
		path       string
		permission string
	}{
		{"POST", "/projects/:id/assets", iam.EditPage},
		{"GET", "/assets/:id/access", iam.ReadPage},
		{"PATCH", "/assets/:id/access", iam.ManageProject},
		{"POST", "/projects/:id/exports", iam.Export},
		{"GET", "/projects/:id/exports", iam.ReadPage},
		{"POST", "/exports/:id/cancel", iam.Export},
		{"POST", "/exports/:id/retry", iam.Export},
		{"DELETE", "/exports/:id", iam.Export},
	}
	for _, row := range rows {
		t.Run(row.method+row.path, func(t *testing.T) {
			accessRepo := &documentAccess{allowed: true, permission: row.permission}
			access, err := iam.NewAccessService(accessRepo)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access, DeliveryAssets: assets, DeliveryExports: exports}}
			router := gin.New()
			router.Handle(row.method, "/api"+row.path, func(c *gin.Context) {
				c.Set("actor", iam.Account{ID: 410349263})
				handled, err := a.authorizeDeliveryDomain(c)
				if !handled {
					t.Fatal("missing entry policy")
				}
				if err != nil {
					a.fail(c, err)
					return
				}
				c.Status(204)
			})
			call := func() *httptest.ResponseRecorder {
				out := httptest.NewRecorder()
				router.ServeHTTP(out, httptest.NewRequest(row.method, "/api"+strings.ReplaceAll(row.path, ":id", strconv.FormatInt(id, 10)), nil))
				return out
			}
			out := call()
			if out.Code != 204 || accessRepo.resolves != 1 || accessRepo.grants != 1 {
				t.Fatal(out.Code, accessRepo, out.Body.String())
			}
			if strings.HasPrefix(row.path, "/assets/") || strings.HasPrefix(row.path, "/exports/") {
				if accessRepo.resource.ID != projectID {
					t.Fatal("requested ID used instead of actual owner", accessRepo.resource)
				}
			}
			accessRepo.allowed = false
			out = call()
			if out.Code != 403 || accessRepo.grants != 2 {
				t.Fatal("revoked request accepted", out.Code, accessRepo)
			}
		})
	}
	// The retired read routes are gone from the router, while the asset DTO still backs the
	// access-state answer and keeps the storage path out of its public fields.
	router := gin.New()
	a := &API{Dependencies: Dependencies{DeliveryAssets: assets, DeliveryExports: exports}}
	a.registerDeliveryDomain(router.Group("/api"))
	for _, path := range []string{
		"/api/assets/" + strconv.FormatInt(id, 10),
		"/api/exports/" + strconv.FormatInt(id, 10),
		"/api/exports/" + strconv.FormatInt(id, 10) + "/snapshot",
	} {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest("GET", path, nil))
		if out.Code != 404 {
			t.Fatalf("removed delivery route remained registered: %s %d", path, out.Code)
		}
	}
	payload, err := json.Marshal(assetDTO(fixture.value))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 9 || strings.Contains(string(payload), "private-") {
		t.Fatal("asset public contract", string(payload))
	}
}
