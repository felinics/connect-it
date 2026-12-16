package linear_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/linear"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountResolverOAuthAndAPIKey(t *testing.T) {
	var seenAuth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "lin_api_bad" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errors": []map[string]any{{"message": "Authentication required"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"id":          "usr_123",
					"name":        "Alice Smith",
					"displayName": "alice",
					"email":       "alice@felinics.dev",
					"avatarUrl":   "https://public.linear.app/avatar.png",
				},
				"organization": map[string]any{
					"id":     "org_456",
					"name":   "Felinics",
					"urlKey": "felinics",
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	resolver := linear.AccountResolver{Endpoint: srv.URL + "/graphql"}

	// OAuth uses Bearer prefix.
	meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "oauth",
		AuthMethodType: connector.AuthOAuth2,
		AccessToken:    "oauth_tok",
	})
	if err != nil {
		t.Fatalf("OAuth FetchAccount: %v", err)
	}
	if meta == nil ||
		meta.AccountID != "usr_123" ||
		meta.Username != "alice" ||
		meta.DisplayName != "Alice Smith" ||
		meta.Email != "alice@felinics.dev" ||
		meta.WorkspaceName != "Felinics" ||
		meta.AvatarURL != "https://public.linear.app/avatar.png" {
		t.Fatalf("unexpected OAuth metadata: %+v", meta)
	}

	// API Key uses raw Authorization header without Bearer prefix.
	meta, err = resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "api_key",
		AuthMethodType: connector.AuthAPIKey,
		AccessToken:    "lin_api_secret",
	})
	if err != nil || meta == nil || meta.WorkspaceName != "Felinics" {
		t.Fatalf("API key FetchAccount: meta=%+v err=%v", meta, err)
	}

	if len(seenAuth) != 2 || seenAuth[0] != "Bearer oauth_tok" || seenAuth[1] != "lin_api_secret" {
		t.Fatalf("unexpected Authorization headers: %v", seenAuth)
	}

	// GraphQL errors without data fail cleanly.
	if _, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "api_key",
		AuthMethodType: connector.AuthAPIKey,
		AccessToken:    "lin_api_bad",
	}); err == nil {
		t.Fatal("expected GraphQL error")
	}
}
