package googleoauth

import (
	"context"
	"errors"
	"net/http"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const defaultUserInfoEndpoint = "https://openidconnect.googleapis.com/v1/userinfo"

// AccountResolver probes Google's OpenID Connect userinfo endpoint for
// non-sensitive Google account and Workspace domain metadata. Endpoint defaults
// to https://openidconnect.googleapis.com/v1/userinfo.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount retrieves the authenticated Google user's identity metadata.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("google account probe: missing access token")
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultUserInfoEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	req.Header.Set("Accept", "application/json")

	var payload struct {
		Sub     string `json:"sub"`
		ID      string `json:"id"`
		Email   string `json:"email"`
		Name    string `json:"name"`
		Picture string `json:"picture"`
		HD      string `json:"hd"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "google"); err != nil {
		return nil, err
	}
	accountID := payload.Sub
	if accountID == "" {
		accountID = payload.ID
	}
	meta := &connector.AccountMetadata{
		AccountID:     accountID,
		Email:         payload.Email,
		DisplayName:   payload.Name,
		WorkspaceName: payload.HD,
		AvatarURL:     payload.Picture,
	}
	return meta.Normalize(), nil
}
