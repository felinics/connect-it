package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/felinics/connect-it/packages/api"
	"github.com/felinics/connect-it/packages/core/connector"
	"github.com/felinics/connect-it/packages/core/crypto"
	"github.com/felinics/connect-it/packages/core/registry"
	"github.com/felinics/connect-it/packages/service/authsvc"
	"github.com/felinics/connect-it/packages/service/catalogsvc"
	"github.com/felinics/connect-it/packages/service/configsvc"
	"github.com/felinics/connect-it/packages/service/connsvc"
	"github.com/felinics/connect-it/packages/service/oauthsvc"
	"github.com/felinics/connect-it/packages/service/testutil"
)

func TestHTTPConnectionsAccountMetadata(t *testing.T) {
	q, _ := testutil.NewMemQueries()
	kr, err := crypto.ParseKeyring("1:" + strings.Repeat("dd", 32))
	if err != nil {
		t.Fatal(err)
	}

	var failProbe atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "oauth-secret-at", "refresh_token": "oauth-secret-rt", "expires_in": 3600,
		})
	}))
	t.Cleanup(provider.Close)

	reg := registry.New()
	reg.MustRegister(connector.Definition{
		Type: "github_mock", Name: "GitHub Mock", ConfigSchemaVersion: 1,
		ConfigFields: []connector.ConfigField{
			{Key: "client_id", Label: "Client ID", InputType: connector.InputText, Required: true},
			{Key: "client_secret", Label: "Client Secret", InputType: connector.InputText, Required: true, Secret: true},
		},
		AuthMethods: []connector.AuthMethod{
			{
				Key: "oauth", Type: connector.AuthOAuth2, Label: "OAuth",
				OAuth: &connector.OAuthConfig{
					AuthorizationEndpoint: "https://provider.example/authorize",
					TokenEndpoint:         provider.URL + "/token",
				},
			},
			{
				Key: "pat", Type: connector.AuthAPIKey, Label: "PAT",
				CredentialFields: []connector.ConfigField{
					{Key: "token", Label: "Token", InputType: connector.InputText, Required: true, Secret: true},
				},
			},
		},
		Implementation: connector.RemoteMCP{Endpoint: "https://mcp.example.com"},
		AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
			if failProbe.Load() {
				return nil, errors.New("github_mock account probe: HTTP 502")
			}
			return &connector.AccountMetadata{
				AccountID:     "123456",
				Username:      "felinics-bot",
				Email:         "bot@felinics.dev",
				DisplayName:   "Felinics Bot",
				WorkspaceName: "felinics",
				AvatarURL:     "https://avatars.githubusercontent.com/u/123456",
			}, nil
		}),
	})

	cfg := configsvc.New(q, reg, kr)
	auth := authsvc.New(q)
	cat := catalogsvc.New(reg, cfg)
	oauth := oauthsvc.New(q, reg, cfg, kr, provider.Client(), "http://connect.test")
	conns := connsvc.New(q, reg, cfg, kr).WithHTTPClient(provider.Client())

	t.Setenv(authsvc.EnvAdminPassword, adminPassword)
	if err := auth.EnsureAdminFromEnv(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Put(t.Context(), "github_mock",
		map[string]any{"client_id": "cid"},
		map[string]string{"client_secret": "cs"}, time.Time{}); err != nil {
		t.Fatal(err)
	}

	e := api.New(api.Deps{
		Registry: reg, Store: q, Config: cfg, Catalog: cat, Auth: auth,
		OAuth: oauth, Conns: conns,
		CookieSecret: []byte("test-cookie-secret"),
	})
	srv := httptest.NewServer(e)
	t.Cleanup(srv.Close)

	plaintext, _, err := auth.CreateAPIToken(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	bh := http.Header{}
	bh.Set("Authorization", "Bearer "+plaintext)

	// 1. OAuth flow populates `account` on GET /v1/connections/:id.
	resp, body := doReq(t, http.MethodPost, srv.URL+"/v1/connections/oauth",
		`{"connector_type":"github_mock","auth_method":"oauth","alias":"github-felinics"}`, bh)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("begin oauth: %d %s", resp.StatusCode, body)
	}
	var begin struct {
		ConnectionID     string `json:"connection_id"`
		AuthorizationURL string `json:"authorization_url"`
	}
	if err := json.Unmarshal([]byte(body), &begin); err != nil {
		t.Fatal(err)
	}

	// Pending connection omits `account`.
	resp, body = doReq(t, http.MethodGet, srv.URL+"/v1/connections/"+begin.ConnectionID, "", bh)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `"account"`) {
		t.Fatalf("pending connection should omit account: %d %s", resp.StatusCode, body)
	}

	parsedAuthURL, err := url.Parse(begin.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	cbResp, err := http.Get(srv.URL + "/v1/oauth/callback?state=" + url.QueryEscape(parsedAuthURL.Query().Get("state")) + "&code=abc")
	if err != nil {
		t.Fatal(err)
	}
	cbResp.Body.Close()

	resp, body = doReq(t, http.MethodGet, srv.URL+"/v1/connections/"+begin.ConnectionID, "", bh)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get active connection: %d %s", resp.StatusCode, body)
	}
	var view connsvc.ConnectionView
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("decode ConnectionView: %v (%s)", err, body)
	}
	if view.Status != "active" || view.Account == nil ||
		view.Account.AccountID != "123456" ||
		view.Account.Username != "felinics-bot" ||
		view.Account.Email != "bot@felinics.dev" ||
		view.Account.DisplayName != "Felinics Bot" ||
		view.Account.WorkspaceName != "felinics" ||
		view.Account.AvatarURL != "https://avatars.githubusercontent.com/u/123456" {
		t.Fatalf("unexpected active connection view: %+v (%s)", view, body)
	}
	if strings.Contains(body, "oauth-secret-at") || strings.Contains(body, "oauth-secret-rt") {
		t.Fatalf("connection response leaked OAuth tokens: %s", body)
	}

	// 2. API Key creation with failing probe still returns 201 and omits `account`.
	failProbe.Store(true)
	resp, body = doReq(t, http.MethodPost, srv.URL+"/v1/connections/api-key",
		`{"connector_type":"github_mock","auth_method":"pat","alias":"pat-degraded","fields":{"token":"pat-secret-value"}}`, bh)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create api-key with failing probe: %d %s", resp.StatusCode, body)
	}
	var created struct {
		ConnectionID string `json:"connection_id"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	resp, body = doReq(t, http.MethodGet, srv.URL+"/v1/connections/"+created.ConnectionID, "", bh)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, `"account"`) || strings.Contains(body, "pat-secret-value") {
		t.Fatalf("degraded api-key get: %d %s", resp.StatusCode, body)
	}

	// 3. Admin GET /admin/connections includes `account` for resolved connections
	// and omits it for unresolved connections.
	adminHeaders := adminLogin(t, srv)
	resp, body = doReq(t, http.MethodGet, srv.URL+"/admin/connections", "", adminHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin list: %d %s", resp.StatusCode, body)
	}
	var list []connsvc.ConnectionView
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("decode admin list: %v (%s)", err, body)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 connections in admin list, got %d", len(list))
	}
	sawWithAccount, sawWithoutAccount := false, false
	for _, item := range list {
		switch item.ID.String() {
		case begin.ConnectionID:
			if item.Account != nil && item.Account.Username == "felinics-bot" {
				sawWithAccount = true
			}
		case created.ConnectionID:
			if item.Account == nil {
				sawWithoutAccount = true
			}
		}
	}
	if !sawWithAccount || !sawWithoutAccount {
		t.Fatalf("unexpected admin list account metadata: %+v", list)
	}
}
