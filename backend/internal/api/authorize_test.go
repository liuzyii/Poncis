package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

func TestIdentityPoliciesUseOnlyTheServerActor(t *testing.T) {
	for _, test := range []struct {
		name          string
		actor         any
		signed, admin biz.Code
	}{
		{"absent", nil, biz.CodeUnauthorized, biz.CodeUnauthorized},
		{"wrong type", map[string]any{"id": 7, "admin": true}, biz.CodeUnauthorized, biz.CodeUnauthorized},
		{"zero id administrator", iam.Account{Admin: true}, biz.CodeUnauthorized, biz.CodeUnauthorized},
		{"negative id", iam.Account{ID: -1}, biz.CodeUnauthorized, biz.CodeUnauthorized},
		{"ordinary account", iam.Account{ID: 7}, "", biz.CodeForbidden},
		{"administrator", iam.Account{ID: 7, Admin: true}, "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := &gin.Context{}
			if test.actor != nil {
				c.Set("actor", test.actor)
			}
			for _, policy := range []struct {
				name string
				rule authorization
				want biz.Code
			}{
				{"signed in", signedIn, test.signed}, {"administrator", administrator, test.admin},
			} {
				err := policy.rule(c)
				var failure *biz.Error
				if policy.want == "" {
					if err != nil {
						t.Fatalf("%s: %v", policy.name, err)
					}
				} else if !errors.As(err, &failure) || failure.Code != policy.want {
					t.Fatalf("%s: want %s, got %v", policy.name, policy.want, err)
				}
			}
		})
	}
}

type authorizationRepository struct {
	permissions []string
	reads       int
}

func (r *authorizationRepository) Resolve(_ context.Context, resource iam.Resource) (iam.Scope, error) {
	return iam.Scope{Kind: "project", ID: resource.ID}, nil
}
func (r *authorizationRepository) Grants(context.Context, int64, iam.Scope) (iam.GrantSnapshot, error) {
	r.reads++
	return iam.GrantSnapshot{
		Direct: iam.Grant{Exists: true, Active: true, Permissions: r.permissions},
		Team:   iam.Grant{Exists: true, Active: true},
	}, nil
}

func TestPermissionPolicyPublishesOnlyAuthorizedResolvedScope(t *testing.T) {
	for _, test := range []struct {
		name                    string
		permissions, additional []string
		allowed                 bool
	}{
		{"denied", nil, nil, false},
		{"allowed", []string{iam.ReadPage}, nil, true},
		{"missing additional permission", []string{iam.ReadPage}, []string{iam.EditTranslation}, false},
		{"all permissions", []string{iam.ReadPage, iam.EditTranslation}, []string{iam.EditTranslation}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &authorizationRepository{permissions: test.permissions}
			access, err := iam.NewAccessService(repository)
			if err != nil {
				t.Fatal(err)
			}
			a := &API{Dependencies: Dependencies{Access: access}}
			request, err := http.NewRequest(http.MethodGet, "/projects/43", nil)
			if err != nil {
				t.Fatal(err)
			}
			c := &gin.Context{Request: request, Params: gin.Params{{Key: "id", Value: "43"}}}
			c.Set("actor", iam.Account{ID: 7})
			err = a.requirePermission(iam.ResourceProject, iam.ReadPage, test.additional...)(c)
			if repository.reads != 1 {
				t.Fatalf("permissions must share one grant snapshot, got %d reads", repository.reads)
			}
			if !test.allowed {
				var failure *biz.Error
				if !errors.As(err, &failure) || failure.Code != biz.CodeForbidden {
					t.Fatalf("denied capability: %v", err)
				}
				if _, exists := c.Get("scopeAuthorization"); exists {
					t.Fatal("denied permission published an authorized scope")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			scope := authorizedScope(c)
			if scope.Scope.Kind != "project" || scope.Scope.ID != 43 || !slices.Contains(scope.Capabilities.Permissions, iam.ReadPage) {
				t.Fatalf("resolved scope/capabilities: %+v", scope)
			}
		})
	}
}

func TestTextCheckRequiresReadAndEitherEditingPermission(t *testing.T) {
	for _, test := range []struct {
		permissions []string
		allowed     bool
	}{
		{[]string{iam.ReadPage, iam.EditTranslation}, true},
		{[]string{iam.ReadPage, iam.Select}, true},
		{[]string{iam.ReadPage}, false},
		{[]string{iam.EditTranslation, iam.Select}, false},
	} {
		repository := &authorizationRepository{permissions: test.permissions}
		access, err := iam.NewAccessService(repository)
		if err != nil {
			t.Fatal(err)
		}
		a := &API{Dependencies: Dependencies{Access: access}}
		request, _ := http.NewRequest(http.MethodPost, "/pages/43/check-text", nil)
		c := &gin.Context{Request: request, Params: gin.Params{{Key: "id", Value: "43"}}}
		c.Set("actor", iam.Account{ID: 7})
		err = a.authorizeTextCheck(c)
		if (err == nil) != test.allowed || repository.reads != 1 {
			t.Fatalf("permissions=%v: allowed=%v, reads=%d, error=%v", test.permissions, test.allowed, repository.reads, err)
		}
		if _, published := c.Get("scopeAuthorization"); published != test.allowed {
			t.Fatalf("denied check published an authorized scope: %v", test.permissions)
		}
	}
}
