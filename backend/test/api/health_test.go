//go:build api

package api_test

import (
	"net/http"
	"os"
	"strings"
	"testing"

	testkit "poncis/backend/test"
)

func TestAPIHealth(t *testing.T) {
	client := testkit.New(t)
	expected, err := os.ReadFile("../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	identity := client.Map(t, http.MethodGet, "/healthz", nil, http.StatusOK)
	if identity["version"] != strings.TrimSpace(string(expected)) || identity["revision"] == "" || identity["revision"] == "unknown" {
		t.Fatal("the running build does not report its packaged release identity", identity)
	}
	client.Must(t, http.MethodGet, "/livez", nil, http.StatusOK)
	client.Must(t, http.MethodGet, "/readyz", nil, http.StatusOK)
}
