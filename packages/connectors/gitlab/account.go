package gitlab

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const defaultUserEndpoint = "https://gitlab.com/api/v4/user"

// AccountResolver probes GitLab's /api/v4/user endpoint for non-sensitive
// account identity metadata. Endpoint defaults to https://gitlab.com/api/v4/user.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount retrieves the authenticated GitLab user's identity metadata.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("gitlab account probe: missing access token")
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultUserEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	req.Header.Set("Accept", "application/json")

	var payload struct {
		ID          int64  `json:"id"`
		Username    string `json:"username"`
		Name        string `json:"name"`
		Email       string `json:"email"`
		PublicEmail string `json:"public_email"`
		AvatarURL   string `json:"avatar_url"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "gitlab"); err != nil {
		return nil, err
	}
	email := payload.Email
	if email == "" {
		email = payload.PublicEmail
	}
	meta := &connector.AccountMetadata{
		Username:    payload.Username,
		Email:       email,
		DisplayName: payload.Name,
		AvatarURL:   payload.AvatarURL,
	}
	if payload.ID > 0 {
		meta.AccountID = strconv.FormatInt(payload.ID, 10)
	}
	return meta.Normalize(), nil
}
