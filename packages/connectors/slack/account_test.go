package slack_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/slack"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/auth.test" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer xoxp_valid" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":    false,
				"error": "invalid_auth",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"team":    "Felinics HQ",
			"team_id": "T12345",
			"user":    "grace",
			"user_id": "U98765",
		})
	}))
	t.Cleanup(srv.Close)

	resolver := slack.AccountResolver{Endpoint: srv.URL + "/api/auth.test"}
	meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "oauth",
		AuthMethodType: connector.AuthOAuth2,
		AccessToken:    "xoxp_valid",
	})
	if err != nil {
		t.Fatalf("FetchAccount: %v", err)
	}
	if meta == nil ||
		meta.AccountID != "U98765" ||
		meta.Username != "grace" ||
		meta.WorkspaceName != "Felinics HQ" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	_, err = resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:  srv.Client(),
		AccessToken: "xoxp_revoked",
	})
	if err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Fatalf("expected invalid_auth error, got %v", err)
	}
}
