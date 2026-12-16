package googleoauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/internal/googleoauth"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestMethodIncludesIdentityScopesWithoutDuplicates(t *testing.T) {
	method := googleoauth.Method(
		"https://www.googleapis.com/auth/userinfo.profile",
		"https://www.googleapis.com/auth/gmail.readonly",
	)
	scopes := method.OAuth.Scopes
	for _, want := range []string{
		"https://www.googleapis.com/auth/userinfo.profile",
		"https://www.googleapis.com/auth/gmail.readonly",
		"openid",
		"https://www.googleapis.com/auth/userinfo.email",
	} {
		if !slices.Contains(scopes, want) {
			t.Fatalf("missing scope %q in %v", want, scopes)
		}
	}
	if len(scopes) != 4 {
		t.Fatalf("expected 4 deduplicated scopes, got %d: %v", len(scopes), scopes)
	}
}

func TestAccountResolver(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/userinfo" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer ya29.test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sub":     "10987654321",
			"email":   "alice@felinics.dev",
			"name":    "Alice Smith",
			"picture": "https://lh3.googleusercontent.com/a/alice",
			"hd":      "felinics.dev",
		})
	}))
	t.Cleanup(srv.Close)

	resolver := googleoauth.AccountResolver{Endpoint: srv.URL + "/v1/userinfo"}
	meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
		HTTPClient:     srv.Client(),
		AuthMethod:     "oauth",
		AuthMethodType: connector.AuthOAuth2,
		AccessToken:    "ya29.test",
	})
	if err != nil {
		t.Fatalf("FetchAccount: %v", err)
	}
	if meta == nil ||
		meta.AccountID != "10987654321" ||
		meta.Email != "alice@felinics.dev" ||
		meta.DisplayName != "Alice Smith" ||
		meta.WorkspaceName != "felinics.dev" ||
		meta.AvatarURL != "https://lh3.googleusercontent.com/a/alice" {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
}
