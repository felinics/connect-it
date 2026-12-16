package oauthsvc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/felinics/connect-it/packages/core/connector"
	"github.com/felinics/connect-it/packages/core/crypto"
	"github.com/felinics/connect-it/packages/core/registry"
	"github.com/felinics/connect-it/packages/service/configsvc"
	"github.com/felinics/connect-it/packages/service/connsvc"
	"github.com/felinics/connect-it/packages/service/oauthsvc"
	"github.com/felinics/connect-it/packages/service/testutil"
)

func TestOAuthCallbackAndReauthAccountMetadata(t *testing.T) {
	q, _ := testutil.NewMemQueries()
	kr, err := crypto.ParseKeyring("1:" + strings.Repeat("bb", 32))
	if err != nil {
		t.Fatal(err)
	}

	var (
		issuedToken atomic.Value
		probeMode   atomic.Value
	)
	issuedToken.Store("at-alice-secret")
	probeMode.Store("alice")

	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  issuedToken.Load().(string),
				"refresh_token": "rt-secret",
				"expires_in":    3600,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)

	reg := registry.New()
	reg.MustRegister(connector.Definition{
		Type: "example_oauth", Name: "Example OAuth", ConfigSchemaVersion: 1,
		ConfigFields: []connector.ConfigField{
			{Key: "client_id", Label: "Client ID", InputType: connector.InputText, Required: true},
			{Key: "client_secret", Label: "Client Secret", InputType: connector.InputText, Required: true, Secret: true},
		},
		AuthMethods: []connector.AuthMethod{{
			Key: "oauth", Type: connector.AuthOAuth2, Label: "OAuth",
			OAuth: &connector.OAuthConfig{
				AuthorizationEndpoint: "https://provider.example/authorize",
				TokenEndpoint:         provider.URL + "/token",
				Scopes:                []string{"read:user"},
				UsePKCE:               true,
			},
		}},
		Implementation: connector.RemoteMCP{Endpoint: "https://mcp.example.com"},
		AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
			switch probeMode.Load().(string) {
			case "alice":
				return &connector.AccountMetadata{
					AccountID:     "101",
					Username:      "alice",
					Email:         "alice@felinics.dev",
					DisplayName:   "Alice",
					WorkspaceName: "felinics",
					AvatarURL:     "https://cdn.example.com/alice.png",
				}, nil
			case "bob":
				return &connector.AccountMetadata{
					AccountID:     "202",
					Username:      "bob",
					Email:         "bob@felinics.dev",
					DisplayName:   "Bob",
					WorkspaceName: "felinics-ops",
				}, nil
			default:
				return nil, errors.New("example_oauth account probe: HTTP 503")
			}
		}),
	})

	cfg := configsvc.New(q, reg, kr)
	if _, err := cfg.Put(context.Background(), "example_oauth",
		map[string]any{"client_id": "cid"},
		map[string]string{"client_secret": "csecret"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	oauth := oauthsvc.New(q, reg, cfg, kr, provider.Client(), "https://connect.internal")
	conns := connsvc.New(q, reg, cfg, kr)
	ctx := context.Background()

	// 1. Initial OAuth callback probes and writes Alice's account metadata.
	begin, err := oauth.Begin(ctx, "example_oauth", "oauth", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := oauth.HandleCallback(ctx, stateFrom(t, begin.AuthorizationURL), "code-1"); err != nil {
		t.Fatalf("HandleCallback(initial): %v", err)
	}
	view, err := conns.Get(ctx, begin.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "active" || view.Account == nil ||
		view.Account.AccountID != "101" ||
		view.Account.Username != "alice" ||
		view.Account.WorkspaceName != "felinics" {
		t.Fatalf("expected Alice's account metadata, got %+v", view)
	}

	// 2. Reauth updates account metadata when the probe succeeds with Bob.
	issuedToken.Store("at-bob-secret")
	probeMode.Store("bob")
	reauth, err := oauth.BeginReauth(ctx, begin.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := oauth.HandleCallback(ctx, stateFrom(t, reauth.AuthorizationURL), "code-2"); err != nil {
		t.Fatalf("HandleCallback(reauth ok): %v", err)
	}
	view, err = conns.Get(ctx, begin.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "active" || view.Account == nil ||
		view.Account.AccountID != "202" ||
		view.Account.Username != "bob" ||
		view.Account.WorkspaceName != "felinics-ops" {
		t.Fatalf("expected updated Bob account metadata after reauth, got %+v", view)
	}

	// 3. Reauth with failing probe logs structured warn, does not fail reauth,
	// and preserves previously stored account metadata.
	var logBuf bytes.Buffer
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })

	issuedToken.Store("at-reauth-secret-token")
	probeMode.Store("fail")
	reauthFail, err := oauth.BeginReauth(ctx, begin.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := oauth.HandleCallback(ctx, stateFrom(t, reauthFail.AuthorizationURL), "code-3"); err != nil {
		t.Fatalf("reauth callback must not fail when probe fails: %v", err)
	}
	view, err = conns.Get(ctx, begin.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "active" || view.Account == nil || view.Account.Username != "bob" {
		t.Fatalf("failed reauth probe should keep connection active and preserve prior metadata, got %+v", view)
	}
	if !strings.Contains(logBuf.String(), `"level":"WARN"`) ||
		strings.Contains(logBuf.String(), "at-reauth-secret-token") {
		t.Fatalf("unexpected warn log content: %s", logBuf.String())
	}

	// 4. Initial OAuth with failing probe still activates the connection with nil account.
	logBuf.Reset()
	issuedToken.Store("at-initial-secret-token")
	probeMode.Store("fail")
	beginDegraded, err := oauth.Begin(ctx, "example_oauth", "oauth", "degraded")
	if err != nil {
		t.Fatal(err)
	}
	if err := oauth.HandleCallback(ctx, stateFrom(t, beginDegraded.AuthorizationURL), "code-4"); err != nil {
		t.Fatalf("initial callback must not fail when probe fails: %v", err)
	}
	degradedView, err := conns.Get(ctx, beginDegraded.ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	if degradedView.Status != "active" || degradedView.Account != nil {
		t.Fatalf("expected active connection with nil account on initial probe failure, got %+v", degradedView)
	}
	if !strings.Contains(logBuf.String(), `"level":"WARN"`) ||
		strings.Contains(logBuf.String(), "at-initial-secret-token") {
		t.Fatalf("unexpected warn log on initial probe failure: %s", logBuf.String())
	}
}
