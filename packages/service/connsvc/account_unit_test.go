package connsvc_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/connect-it/packages/core/connector"
	"github.com/felinics/connect-it/packages/core/crypto"
	"github.com/felinics/connect-it/packages/core/registry"
	"github.com/felinics/connect-it/packages/service/configsvc"
	"github.com/felinics/connect-it/packages/service/connsvc"
	"github.com/felinics/connect-it/packages/service/testutil"
)

func TestCreateAPIKeyAccountMetadataWriteAndDegradation(t *testing.T) {
	q, _ := testutil.NewMemQueries()
	kr, err := crypto.ParseKeyring("1:" + strings.Repeat("aa", 32))
	if err != nil {
		t.Fatal(err)
	}

	probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "lin_api_fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal_upstream_detail"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "usr_99",
			"login": "felinics-bot",
			"name":  "Felinics Bot",
			"email": "bot@felinics.dev",
			"org":   "Felinics",
		})
	}))
	t.Cleanup(probeSrv.Close)

	reg := registry.New()
	reg.MustRegister(connector.Definition{
		Type: "linear_probe", Name: "Linear Probe", ConfigSchemaVersion: 1,
		AuthMethods: []connector.AuthMethod{{
			Key: "api_key", Type: connector.AuthAPIKey, Label: "API Key",
			CredentialFields: []connector.ConfigField{{
				Key: "token", Label: "API Key", InputType: connector.InputText, Required: true, Secret: true,
			}},
		}},
		Implementation: connector.RemoteMCP{Endpoint: "https://mcp.linear.app/mcp"},
		AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeSrv.URL+"/me", nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", input.AccessToken)
			resp, err := input.HTTPClient.Do(req)
			if err != nil {
				return nil, err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil, errors.New("linear_probe account probe: HTTP 500")
			}
			var payload struct {
				ID    string `json:"id"`
				Login string `json:"login"`
				Name  string `json:"name"`
				Email string `json:"email"`
				Org   string `json:"org"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
				return nil, err
			}
			return &connector.AccountMetadata{
				AccountID:     payload.ID,
				Username:      payload.Login,
				DisplayName:   payload.Name,
				Email:         payload.Email,
				WorkspaceName: payload.Org,
			}, nil
		}),
	})
	reg.MustRegister(connector.Definition{
		Type: "no_probe", Name: "No Probe", ConfigSchemaVersion: 1,
		AuthMethods: []connector.AuthMethod{{
			Key: "api_key", Type: connector.AuthAPIKey, Label: "API Key",
			CredentialFields: []connector.ConfigField{{
				Key: "token", Label: "API Key", InputType: connector.InputText, Required: true, Secret: true,
			}},
		}},
		Implementation: connector.RemoteMCP{Endpoint: "https://mcp.example.com/mcp"},
	})

	svc := connsvc.New(q, reg, configsvc.New(q, reg, kr), kr).WithHTTPClient(probeSrv.Client())
	ctx := context.Background()

	// 1. Successful probe persists AccountMetadata and exposes it via Get & List.
	okID, err := svc.CreateAPIKey(ctx, "linear_probe", "api_key", "work-linear", map[string]string{
		"token": "lin_api_ok_secret",
	})
	if err != nil {
		t.Fatalf("CreateAPIKey(ok): %v", err)
	}
	view, err := svc.Get(ctx, okID)
	if err != nil {
		t.Fatalf("Get(ok): %v", err)
	}
	if view.Status != "active" || view.Account == nil ||
		view.Account.AccountID != "usr_99" ||
		view.Account.Username != "felinics-bot" ||
		view.Account.WorkspaceName != "Felinics" ||
		view.Account.Email != "bot@felinics.dev" {
		t.Fatalf("unexpected view with account metadata: %+v", view)
	}
	rawView, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawView), "lin_api_ok_secret") {
		t.Fatalf("ConnectionView leaked API key: %s", rawView)
	}

	// 2. Probe failure logs structured warn without credentials and still succeeds.
	var logBuf bytes.Buffer
	prevLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLog) })

	degradedID, err := svc.CreateAPIKey(ctx, "linear_probe", "api_key", "degraded", map[string]string{
		"token": "lin_api_fail",
	})
	if err != nil {
		t.Fatalf("CreateAPIKey should not fail when probe fails: %v", err)
	}
	degradedView, err := svc.Get(ctx, degradedID)
	if err != nil {
		t.Fatalf("Get(degraded): %v", err)
	}
	if degradedView.Status != "active" || degradedView.Account != nil {
		t.Fatalf("expected active connection with nil account, got %+v", degradedView)
	}
	if !strings.Contains(logBuf.String(), `"level":"WARN"`) || !strings.Contains(logBuf.String(), degradedID.String()) {
		t.Fatalf("expected structured warn log on probe failure, got: %s", logBuf.String())
	}
	if strings.Contains(logBuf.String(), "lin_api_fail") {
		t.Fatalf("warn log leaked API key: %s", logBuf.String())
	}

	// 3. Connector without AccountResolver skips probing and omits account in JSON.
	noProbeID, err := svc.CreateAPIKey(ctx, "no_probe", "api_key", "", map[string]string{
		"token": "tok_plain",
	})
	if err != nil {
		t.Fatalf("CreateAPIKey(no_probe): %v", err)
	}
	noProbeView, err := svc.Get(ctx, noProbeID)
	if err != nil {
		t.Fatalf("Get(no_probe): %v", err)
	}
	rawNoProbe, err := json.Marshal(noProbeView)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawNoProbe), `"account"`) {
		t.Fatalf("nil account must be omitted from JSON: %s", rawNoProbe)
	}

	// 4. List returns all 3 connections with matching account metadata.
	list, err := svc.List(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("List: len=%d err=%v", len(list), err)
	}
	foundWithAccount := false
	for _, item := range list {
		if item.ID == okID && item.Account != nil && item.Account.Username == "felinics-bot" {
			foundWithAccount = true
		}
	}
	if !foundWithAccount {
		t.Fatalf("List did not include account metadata for okID: %+v", list)
	}
}
