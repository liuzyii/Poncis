package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/iam"
)

// Existing read/decision fixtures never resolve an invitee; the expanded reader contract stays
// explicit without changing their permission assertions.
func (*requestEntryReader) AccountIDByEmail(context.Context, string) (int64, error) {
	return 0, &biz.Error{Code: biz.CodeNotFound, Message: "Account not found"}
}

type invitationEntryReader struct {
	requestEntryReader
	emails    []string
	recipient int64
	err       error
}

func (r *invitationEntryReader) AccountIDByEmail(_ context.Context, email string) (int64, error) {
	r.emails = append(r.emails, email)
	return r.recipient, r.err
}

type invitationRepository struct {
	requestCommandRepository
	creates      int
	roleReads    int
	subjectReads int
	creator      bool
	subject      iam.MembershipSubject
	unknown      bool
	member       bool
}

func (r *invitationRepository) WithinRequest(ctx context.Context, scope iam.Scope, run func(iam.RequestWriter) error) error {
	r.calls++
	r.scope = scope
	return run(&invitationWriter{requestCommandWriter: &requestCommandWriter{repo: &r.requestCommandRepository}, repo: r})
}

type invitationWriter struct {
	*requestCommandWriter
	repo *invitationRepository
}

func (w *invitationWriter) Role(ctx context.Context, id int64) (iam.Role, error) {
	w.repo.roleReads++
	role, err := w.requestCommandWriter.Role(ctx, id)
	if w.repo.creator {
		code := "creator"
		role.TemplateCode = &code
	}
	return role, err
}
func (w *invitationWriter) Subject(_ context.Context, id int64) (iam.MembershipSubject, error) {
	w.repo.subjectReads++
	if w.repo.unknown {
		return iam.MembershipSubject{}, &biz.Error{Code: biz.CodeNotFound, Message: "Account not found"}
	}
	subject := w.repo.subject
	subject.ID = id
	return subject, nil
}
func (w *invitationWriter) Member(context.Context, int64) (*iam.Membership, error) {
	if w.repo.member {
		return &iam.Membership{Active: true}, nil
	}
	return nil, nil
}
func (w *invitationWriter) Create(_ context.Context, value iam.MembershipRequest) (iam.MembershipRequest, error) {
	w.repo.creates++
	w.repo.recipient = value.UserID
	value.ID, value.Version = 31, 1
	w.repo.value = value
	return w.repo.value, nil
}

func invitationHTTP(t *testing.T, reader *invitationEntryReader, repo *invitationRepository, grants *requestEntryAccess) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	reads, err := iam.NewRequestService(reader)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := iam.NewRequestCommandService(repo)
	if err != nil {
		t.Fatal(err)
	}
	access, err := iam.NewAccessService(grants)
	if err != nil {
		t.Fatal(err)
	}
	a := &API{Dependencies: Dependencies{Requests: reads, RequestCommands: commands, Access: access}}
	router := gin.New()
	router.Use(a.security())
	group := router.Group("/api", func(c *gin.Context) { c.Set("actor", iam.Account{ID: 1}); c.Next() })
	a.registerRequestWrites(group)
	return router
}
func postInvitation(t *testing.T, router *gin.Engine, scope, body string) *httptest.ResponseRecorder {
	t.Helper()
	out := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/"+scope+"/10/invitations", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(out, req)
	return out
}

func TestInvitationsHTTPResolvesIDAndEmailAfterOneAuthorization(t *testing.T) {
	const recipient int64 = 9007199254740993
	for _, scope := range []string{"teams"} {
		for _, account := range []string{strconv.FormatInt(recipient, 10), " Member@Example.Invalid "} {
			t.Run(scope+"/"+account, func(t *testing.T) {
				reader, repo := &invitationEntryReader{recipient: recipient}, &invitationRepository{}
				grants := &requestEntryAccess{active: true, manage: true}
				router := invitationHTTP(t, reader, repo, grants)
				out := postInvitation(t, router, scope, `{"account":"`+account+`","role_id":"20"}`)
				var payload map[string]any
				if out.Code != 201 || json.Unmarshal(out.Body.Bytes(), &payload) != nil || payload["user_id"] != strconv.FormatInt(recipient, 10) || repo.recipient != recipient || repo.creates != 1 || grants.grants != 1 {
					t.Fatal("identity, decimal wire ID or single authorization changed", out.Code, out.Body.String(), repo, grants.grants)
				}
				if repo.value.Status != "pending" || repo.value.CreatedAt.IsZero() || repo.value.ExpiresAt.Sub(repo.value.CreatedAt).Hours() != 14*24 {
					t.Fatal("invitation lacks its decision window", repo.value)
				}
				if strings.Contains(account, "@") {
					if len(reader.emails) != 1 || reader.emails[0] != "member@example.invalid" {
						t.Fatal("email lookup not normalized/single", reader.emails)
					}
				} else if len(reader.emails) != 0 {
					t.Fatal("ID unnecessarily resolved via email", reader.emails)
				}
			})
		}
	}
}

func TestInvitationsHTTPDoesNotResolveAddressesForUnauthorizedCallers(t *testing.T) {
	reader, repo, grants := &invitationEntryReader{recipient: 43}, &invitationRepository{}, &requestEntryAccess{active: true}
	router := invitationHTTP(t, reader, repo, grants)
	out := postInvitation(t, router, "teams", `{"account":"member@example.invalid","role_id":"20"}`)
	if out.Code != 403 || grants.grants != 1 || len(reader.emails) != 0 || repo.calls != 0 {
		t.Fatal("account lookup or transaction ran before authorization", out.Code, reader.emails, repo)
	}
}

func TestInvitationsHTTPRejectsMalformedOrUnknownAccountsWithoutWrites(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		err  error
		code int
	}{
		{"legacy field", `{"user_id":"43","role_id":"20"}`, nil, 400},
		{"numeric JSON", `{"account":43,"role_id":"20"}`, nil, 400},
		{"omitted", `{"role_id":"20"}`, nil, 400},
		{"zero ID", `{"account":"0","role_id":"20"}`, nil, 400},
		{"display address", `{"account":"Name <member@example.invalid>","role_id":"20"}`, nil, 400},
		{"unknown email", `{"account":"missing@example.invalid","role_id":"20"}`, &biz.Error{Code: biz.CodeNotFound}, 404},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader, repo := &invitationEntryReader{err: test.err}, &invitationRepository{}
			grants := &requestEntryAccess{active: true, manage: true}
			out := postInvitation(t, invitationHTTP(t, reader, repo, grants), "teams", test.body)
			if out.Code != test.code || repo.calls != 0 || repo.creates != 0 || grants.grants != 1 {
				t.Fatal("invalid account reached writes or lost error status", out.Code, out.Body.String(), repo)
			}
		})
	}
}

func TestInvitationsHTTPRetainsInviteEligibilityAndCreatorRules(t *testing.T) {
	for _, test := range []struct {
		name    string
		account string
		repo    invitationRepository
		code    int
		reason  string
	}{
		{name: "self", account: "1", code: 409, reason: "self_request"},
		{name: "unknown ID", account: "43", repo: invitationRepository{unknown: true}, code: 404, reason: "not_found"},
		{name: "disabled", account: "member@example.invalid", repo: invitationRepository{subject: iam.MembershipSubject{Disabled: true}}, code: 409, reason: "account_ineligible"},
		{name: "placeholder", account: "member@example.invalid", repo: invitationRepository{subject: iam.MembershipSubject{IsPlaceholder: true}}, code: 409, reason: "account_ineligible"},
		{name: "reset required", account: "member@example.invalid", repo: invitationRepository{subject: iam.MembershipSubject{NeedsReset: true}}, code: 409, reason: "account_ineligible"},
		{name: "existing member", account: "member@example.invalid", repo: invitationRepository{member: true}, code: 409, reason: "already_member"},
		{name: "creator", account: "member@example.invalid", repo: invitationRepository{creator: true}, code: 409, reason: "conflict"},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader, grants := &invitationEntryReader{recipient: 43}, &requestEntryAccess{active: true, manage: true}
			out := postInvitation(t, invitationHTTP(t, reader, &test.repo, grants), "teams", `{"account":"`+test.account+`","role_id":"20"}`)
			var payload struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if out.Code != test.code || json.Unmarshal(out.Body.Bytes(), &payload) != nil || payload.Error.Code != test.reason || test.repo.creates != 0 || grants.grants != 1 {
				t.Fatal("original Invite rule bypassed", out.Code, out.Body.String(), test.repo)
			}
			if test.repo.creator && test.repo.subjectReads != 0 {
				t.Fatal("creator grant reached recipient processing", test.repo)
			}
		})
	}
}
