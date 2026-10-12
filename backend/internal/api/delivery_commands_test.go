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
	fixture := &deliveryRead{value: delivery.Asset{ID: id, ProjectID: func() *int64 { v := projectID; return &v }(), Purpose: "source_image", Location: delivery.ObjectRef{Bucket: "private-bucket", Key: "private-key"}}, record: delivery.ExportRecord{Task: delivery.ExportTask{ID: id, ProjectID: projectID, Status: "queued"}, Snapshot: delivery.Snapshot{Files: []delivery.ExportFile{{ObjectRef: &delivery.ObjectRef{Bucket: "private-bucket", Key: "private-key"}}}, Output: &delivery.ObjectRef{Bucket: "private-output", Key: "private-output-key"}, Warnings: []delivery.Warning{}}}}
	assets, err := delivery.NewAssetService(fixture, nil, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exports, err := delivery.NewExportService(fixture, nil, delivery.AssetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		method     string
		path       string
		permission string
	}{
		{"POST", "/projects/:id/assets", iam.EditFile},
		{"GET", "/assets/:id", iam.ReadFile},
		{"GET", "/assets/:id/access", iam.ReadFile},
		{"POST", "/assets/:id/verify", iam.EditFile},
		{"PATCH", "/assets/:id/access", iam.ManageProject},
		{"POST", "/projects/:id/exports", iam.Export},
		{"GET", "/projects/:id/exports", iam.ReadFile},
		{"GET", "/exports/:id", iam.ReadFile},
		{"GET", "/exports/:id/snapshot", iam.ReadFile},
		{"POST", "/exports/:id/cancel", iam.Export},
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
	accessRepo := &documentAccess{allowed: true, permission: iam.ReadFile}
	access, err := iam.NewAccessService(accessRepo)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Access: access, DeliveryAssets: assets, DeliveryExports: exports}}
	router := gin.New()
	group := router.Group("/api", func(c *gin.Context) {
		c.Set("actor", iam.Account{ID: 410349263})
		handled, err := a.authorizeDeliveryDomain(c)
		if !handled {
			t.Fatal("unhandled delivery route")
		}
		if err != nil {
			a.fail(c, err)
			c.Abort()
			return
		}
		c.Next()
	})
	a.registerDeliveryDomain(group)
	out := httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/api/exports/"+strconv.FormatInt(id, 10)+"/snapshot", nil))
	if out.Code != 200 || strings.Contains(out.Body.String(), "private-") {
		t.Fatal("physical reference leaked", out.Code, out.Body.String())
	}
	if fixture.record.Snapshot.Files[0].ObjectRef == nil || fixture.record.Snapshot.Output == nil {
		t.Fatal("HTTP redaction mutated frozen repository snapshot")
	}
	fixture.value.Purpose = "export"
	out = httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/api/assets/"+strconv.FormatInt(id, 10), nil))
	if out.Code != 200 {
		t.Fatal("team reader could not read shared export", out.Code)
	}
	var fields map[string]any
	json.Unmarshal(out.Body.Bytes(), &fields)
	if len(fields) != 16 || strings.Contains(out.Body.String(), "private-") {
		t.Fatal("asset public contract", out.Body.String())
	}
	accessRepo.permission = iam.Export
	out = httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/api/assets/"+strconv.FormatInt(id, 10), nil))
	if out.Code != 403 {
		t.Fatal("artifact read did not require file.read")
	}
	fixture.value.ProjectID = nil
	fixture.value.TeamID = nil
	owner := int64(410349263)
	fixture.value.UserID = &owner
	reads := accessRepo.grants
	out = httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/api/assets/"+strconv.FormatInt(id, 10), nil))
	if out.Code != 200 || accessRepo.grants != reads {
		t.Fatal("personal asset attached to an invented scope")
	}
	foreign := int64(3363671541)
	fixture.value.UserID = &foreign
	out = httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/api/assets/"+strconv.FormatInt(id, 10), nil))
	if out.Code != 403 {
		t.Fatal("foreign personal asset disclosed")
	}
}
