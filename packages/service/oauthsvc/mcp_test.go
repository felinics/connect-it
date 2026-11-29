package oauthsvc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/felinics/connect-it/packages/core/connector"
)

func TestDiscoverMCPOAuthCloudflareShape(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set(
				"WWW-Authenticate",
				`Bearer realm="OAuth", resource_metadata="`+server.URL+
					`/.well-known/oauth-protected-resource/mcp", scope="user:read account:read"`,
			)
			w.WriteHeader(http.StatusUnauthorized)
		case "/.well-known/oauth-protected-resource/mcp":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":                 server.URL + "/mcp",
				"authorization_servers":    []string{server.URL},
				"scopes_supported":         []string{"user:read", "account:read"},
				"bearer_methods_supported": []string{"header"},
				"resource_name":            "Cloudflare API MCP Server",
			})
		case "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
				"protected_resources":    []string{server.URL + "/mcp"},
				"registration_endpoint":  server.URL + "/register",
				"scopes_supported": []string{
					"offline_access",
					"user:read",
					"account:read",
					"workers-scripts.write",
					"zone.read",
				},
				"response_types_supported": []string{"code"},
				"response_modes_supported": []string{"query"},
				"grant_types_supported":    []string{"authorization_code", "refresh_token"},
				"token_endpoint_auth_methods_supported": []string{
					"client_secret_basic",
					"client_secret_post",
					"none",
					"private_key_jwt",
				},
				"revocation_endpoint":                            server.URL + "/token",
				"code_challenge_methods_supported":               []string{"S256"},
				"authorization_response_iss_parameter_supported": true,
				"client_id_metadata_document_supported":          true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	discovery, err := discoverMCPOAuth(context.Background(), noRedirectClient(server.Client()), server.URL+"/mcp")
	if err != nil {
		t.Fatalf("discoverMCPOAuth failed: %v", err)
	}
	if discovery.Resource != server.URL+"/mcp" ||
		discovery.Issuer != server.URL ||
		discovery.AuthorizationEndpoint != server.URL+"/authorize" ||
		discovery.TokenEndpoint != server.URL+"/token" ||
		discovery.RegistrationEndpoint != server.URL+"/register" {
		t.Fatalf("unexpected discovery endpoints: %+v", discovery)
	}
	wantScopes := []string{"user:read", "account:read"}
	if !slices.Equal(discovery.Scopes, wantScopes) {
		t.Fatalf("got scopes %v, want %v", discovery.Scopes, wantScopes)
	}
	if got := preferredTokenAuth(discovery.TokenAuthMethods); got != connector.TokenAuthNone {
		t.Fatalf("got token auth %q, want %q", got, connector.TokenAuthNone)
	}
}
