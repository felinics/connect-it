package gitlab_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/gitlab"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v4/user" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer glpat_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           42,
			"username":     "alice",
			"name":         "Alice Smith",
			"email":        "",
			"public_email": "alice@gitlab.example",
			"avatar_url":   "https://gitlab.com/uploads/-/system/user/avatar/42/avatar.png",
		})
	}))
	t.Cleanup(srv.Close)

	resolver := gitlab.AccountResolver{Endpoint: srv.URL + "/api/v4/user"}
	meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "oauth",
		AuthMethodType: connector.AuthOAuth2,
		AccessToken:    "glpat_test",
	})
	if err != nil {
		t.Fatalf("FetchAccount: %v", err)
	}
	if meta == nil ||
		meta.AccountID != "42" ||
		meta.Username != "alice" ||
		meta.DisplayName != "Alice Smith" ||
		meta.Email != "alice@gitlab.example" ||
		meta.AvatarURL != "https://gitlab.com/uploads/-/system/user/avatar/42/avatar.png" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
}
