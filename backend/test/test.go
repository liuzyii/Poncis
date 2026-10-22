//go:build api

// Package test contains the shared HTTP client used by the API end-to-end suite.
// It deliberately depends on the public HTTP surface only: no internal package
// and no database handle is imported here.
package test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	baseURL   = "http://127.0.0.1:8080"
	originURL = "http://localhost:5173"
)

// Account is one fixed development account used by the API suite. The suite is
// intentionally allowed to select different identities so permission and
// visibility behavior is exercised against the real API, not a fake client.
type Account struct {
	Name     string
	Email    string
	Password string
}

// Accounts are the fixed real development identities used by the API suite.
// They are embedded here so the suite has no environment or private-file setup.
func Accounts(t *testing.T) []Account {
	t.Helper()
	return []Account{
		{Name: "Fixture 1", Email: "fixture1@example.invalid", Password: "unused-historical-fixture-1"},
		{Name: "Fixture 2", Email: "fixture2@example.invalid", Password: "unused-historical-fixture-2"},
		{Name: "Fixture 3", Email: "fixture3@example.invalid", Password: "unused-historical-fixture-3"},
		{Name: "Fixture 4", Email: "fixture4@example.invalid", Password: "unused-historical-fixture-4"},
	}
}

// Client is the small request client shared by all api/ subtest files.
type Client struct {
	base string
	http *http.Client
}

// New returns an unauthenticated client against the fixed local API.
func New(t *testing.T) *Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &Client{base: strings.TrimRight(baseURL, "/"), http: &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

// Session logs in with the primary development account.
func Session(t *testing.T) *Client {
	t.Helper()
	return SessionAs(t, Accounts(t)[0])
}

// SessionAs logs in normally and revokes this session when its journey ends.
func SessionAs(t *testing.T, account Account) *Client {
	t.Helper()
	client := New(t)
	var login struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Token string `json:"token"`
	}
	client.JSON(t, http.MethodPost, "/api/auth/login", map[string]any{
		"email": account.Email, "password": account.Password,
	}, http.StatusOK, &login)
	if login.User.ID == "" || login.Token == "" {
		t.Fatal("login response requires an account identity and session token")
	}
	t.Cleanup(func() {
		// Bearer cleanup still works after the journey deliberately clears its cookie.
		status, _ := New(t).Do(t, http.MethodPost, "/api/auth/logout", nil,
			http.Header{"Authorization": {"Bearer " + login.Token}})
		if status != http.StatusNoContent && status != http.StatusUnauthorized {
			t.Errorf("end API session: want 204 or an already revoked 401, got %d", status)
		}
	})
	return client
}

// SessionToken is used only to check replay after logout, never for fixture login.
func (c *Client) SessionToken(t *testing.T) string {
	t.Helper()
	endpoint, err := url.Parse(c.base)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range c.http.Jar.Cookies(endpoint) {
		if cookie.Name == "poncis_session" && cookie.Value != "" {
			return cookie.Value
		}
	}
	t.Fatal("authenticated browser session cookie is missing")
	return ""
}

// Do performs one request and returns status plus body.
func (c *Client) Do(t *testing.T, method, path string, payload any, headers ...http.Header) (int, []byte) {
	t.Helper()
	status, _, body := c.Exchange(t, method, path, payload, headers...)
	return status, body
}

// Exchange also exposes response headers for cursor pagination and HTTP contracts.
// Explicit request headers exercise origin rejection and bearer replay.
func (c *Client) Exchange(t *testing.T, method, path string, payload any, headers ...http.Header) (int, http.Header, []byte) {
	t.Helper()
	var body io.Reader
	if stream, ok := payload.(io.Reader); ok {
		body = stream
	} else if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		request.Header.Set("Origin", originURL)
	}
	for _, overrides := range headers {
		for key, values := range overrides {
			request.Header[http.CanonicalHeaderKey(key)] = values
		}
	}
	response, err := c.http.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, response.Header, raw
}

// Dial uses the same browser session and origin as ordinary HTTP actions.
func (c *Client) Dial(ctx context.Context, path string) (*websocket.Conn, *http.Response, error) {
	endpoint, err := url.Parse(c.base + path)
	if err != nil {
		return nil, nil, err
	}
	endpoint.Scheme = "ws"
	return websocket.Dial(ctx, endpoint.String(), &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: http.Header{"Origin": {originURL}},
	})
}

// Must asserts the status and returns the response body.
func (c *Client) Must(t *testing.T, method, path string, payload any, status int, headers ...http.Header) []byte {
	t.Helper()
	got, body := c.Do(t, method, path, payload, headers...)
	if got != status {
		// Never dump successful login tokens or arbitrary response bodies.
		var response struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &response)
		t.Fatalf("%s %s: want %d, got %d (%s: %s)", method, path, status, got, response.Error.Code, response.Error.Message)
	}
	return body
}

// JSON asserts the status, decodes the response and reports useful context.
func (c *Client) JSON(t *testing.T, method, path string, payload any, status int, target any) {
	t.Helper()
	body := c.Must(t, method, path, payload, status)
	if err := json.Unmarshal(body, target); err != nil {
		t.Fatalf("%s %s: decode %T: %v", method, path, target, err)
	}
}

// Map is a convenience for response objects whose exact shape is not the point
// of the assertion.
func (c *Client) Map(t *testing.T, method, path string, payload any, status int) map[string]any {
	t.Helper()
	var value map[string]any
	c.JSON(t, method, path, payload, status, &value)
	return value
}

// Query encodes each key/value once and preserves existing query parameters.
func Query(path string, pairs ...string) string {
	if len(pairs)%2 != 0 {
		panic("test.Query requires key/value pairs")
	}
	endpoint, err := url.Parse(path)
	if err != nil {
		panic("test.Query requires a valid path")
	}
	query := endpoint.Query()
	for i := 0; i < len(pairs); i += 2 {
		query.Set(pairs[i], pairs[i+1])
	}
	endpoint.RawQuery = query.Encode()
	return endpoint.String()
}
