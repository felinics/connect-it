package github

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const defaultUserEndpoint = "https://api.github.com/user"

// AccountResolver probes GitHub's /user endpoint for non-sensitive account
// identity metadata. Endpoint defaults to https://api.github.com/user.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount retrieves the authenticated GitHub user's identity metadata.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("github account probe: missing access token")
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultUserEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "connect-it")

	var payload struct {
		ID        int64  `json:"id"`
		Login     string `json:"login"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		AvatarURL string `json:"avatar_url"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "github"); err != nil {
		return nil, err
	}
	meta := &connector.AccountMetadata{
		Username:    payload.Login,
		Email:       payload.Email,
		DisplayName: payload.Name,
		AvatarURL:   payload.AvatarURL,
	}
	if payload.ID > 0 {
		meta.AccountID = strconv.FormatInt(payload.ID, 10)
	}
	return meta.Normalize(), nil
}
