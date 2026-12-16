package notion_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/felinics/connect-it/packages/connectors/notion"
	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountResolver(t *testing.T) {
	t.Run("user-owned OAuth bot extracts user and workspace", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/users/me" {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("Notion-Version") == "" || r.Header.Get("Authorization") != "Bearer ntn_user" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object":     "user",
				"id":         "bot-uuid",
				"name":       "Connect It Bot",
				"avatar_url": nil,
				"type":       "bot",
				"bot": map[string]any{
					"workspace_name": "Ada's Workspace",
					"owner": map[string]any{
						"type": "user",
						"user": map[string]any{
							"id":         "user-uuid",
							"name":       "Ada Lovelace",
							"avatar_url": "https://cdn.notion.so/ada.png",
							"person":     map[string]any{"email": "ada@example.com"},
						},
					},
				},
			})
		}))
		t.Cleanup(srv.Close)

		resolver := notion.AccountResolver{Endpoint: srv.URL + "/v1/users/me"}
		meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
			HTTPClient:  srv.Client(),
			AccessToken: "ntn_user",
		})
		if err != nil {
			t.Fatalf("FetchAccount: %v", err)
		}
		if meta == nil ||
			meta.AccountID != "user-uuid" ||
			meta.DisplayName != "Ada Lovelace" ||
			meta.Email != "ada@example.com" ||
			meta.WorkspaceName != "Ada's Workspace" ||
			meta.AvatarURL != "https://cdn.notion.so/ada.png" {
			t.Fatalf("unexpected metadata: %+v", meta)
		}
	})

	t.Run("workspace-owned bot extracts bot name and workspace", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": "user",
				"id":     "bot-uuid",
				"name":   "Team Integration",
				"type":   "bot",
				"bot": map[string]any{
					"workspace_name": "Acme Corp",
					"owner":          map[string]any{"type": "workspace", "workspace": true},
				},
			})
		}))
		t.Cleanup(srv.Close)

		resolver := notion.AccountResolver{Endpoint: srv.URL + "/v1/users/me"}
		meta, err := resolver.FetchAccount(context.Background(), connector.AccountFetchInput{
			HTTPClient:  srv.Client(),
			AccessToken: "ntn_ws",
		})
		if err != nil {
			t.Fatalf("FetchAccount: %v", err)
		}
		if meta == nil ||
			meta.AccountID != "bot-uuid" ||
			meta.DisplayName != "Team Integration" ||
			meta.WorkspaceName != "Acme Corp" {
			t.Fatalf("unexpected metadata: %+v", meta)
		}
	})
}
