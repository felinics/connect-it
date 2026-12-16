package notion

import (
	"context"
	"errors"
	"net/http"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const (
	defaultMeEndpoint = "https://api.notion.com/v1/users/me"
	notionAPIVersion  = "2022-06-28"
)

// AccountResolver probes Notion's /v1/users/me endpoint for non-sensitive
// account and workspace identity metadata. Endpoint defaults to
// https://api.notion.com/v1/users/me.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount retrieves the authenticated Notion user or bot workspace
// metadata. When a bot token is owned by an authorizing user, the user's
// identifying fields are preferred while preserving bot.workspace_name.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("notion account probe: missing access token")
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultMeEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	req.Header.Set("Notion-Version", notionAPIVersion)
	req.Header.Set("Accept", "application/json")

	type personDetails struct {
		Email string `json:"email"`
	}
	type ownerUser struct {
		ID        string         `json:"id"`
		Name      string         `json:"name"`
		AvatarURL string         `json:"avatar_url"`
		Person    *personDetails `json:"person"`
	}
	var payload struct {
		ID        string         `json:"id"`
		Name      string         `json:"name"`
		AvatarURL string         `json:"avatar_url"`
		Person    *personDetails `json:"person"`
		Bot       *struct {
			WorkspaceName string `json:"workspace_name"`
			Owner         *struct {
				Type string     `json:"type"`
				User *ownerUser `json:"user"`
			} `json:"owner"`
		} `json:"bot"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "notion"); err != nil {
		return nil, err
	}

	meta := &connector.AccountMetadata{
		AccountID:   payload.ID,
		DisplayName: payload.Name,
		AvatarURL:   payload.AvatarURL,
	}
	if payload.Person != nil {
		meta.Email = payload.Person.Email
	}
	if payload.Bot != nil {
		meta.WorkspaceName = payload.Bot.WorkspaceName
		if payload.Bot.Owner != nil && payload.Bot.Owner.Type == "user" && payload.Bot.Owner.User != nil {
			u := payload.Bot.Owner.User
			if u.ID != "" {
				meta.AccountID = u.ID
			}
			if u.Name != "" {
				meta.DisplayName = u.Name
			}
			if u.AvatarURL != "" {
				meta.AvatarURL = u.AvatarURL
			}
			if u.Person != nil && u.Person.Email != "" {
				meta.Email = u.Person.Email
			}
		}
	}
	return meta.Normalize(), nil
}
