package github_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/github"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/user" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer gho_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("User-Agent") == "" {
			t.Errorf("expected User-Agent header")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         123456,
			"login":      "felinics-bot",
			"name":       "Felinics Bot",
			"email":      "bot@felinics.dev",
			"avatar_url": "https://avatars.githubusercontent.com/u/123456",
		})
	}))
	t.Cleanup(srv.Close)

	resolver := github.AccountResolver{Endpoint: srv.URL + "/user"}
	meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "oauth",
		AuthMethodType: connector.AuthOAuth2,
		AccessToken:    "gho_test",
	})
	if err != nil {
		t.Fatalf("FetchAccount: %v", err)
	}
	if meta == nil ||
		meta.AccountID != "123456" ||
		meta.Username != "felinics-bot" ||
		meta.DisplayName != "Felinics Bot" ||
		meta.Email != "bot@felinics.dev" ||
		meta.AvatarURL != "https://avatars.githubusercontent.com/u/123456" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	if _, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:  srv.Client(),
		AccessToken: "bad",
	}); err == nil {
		t.Fatal("expected error on 401 response")
	}
}
