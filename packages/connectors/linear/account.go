package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const (
	defaultGraphQLEndpoint = "https://api.linear.app/graphql"
	viewerOrgQuery         = `query { viewer { id name displayName email avatarUrl } organization { id name urlKey } }`
)

// AccountResolver probes Linear's GraphQL API for the authenticated viewer and
// organization. Endpoint defaults to https://api.linear.app/graphql.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount queries Linear's viewer and organization fields. OAuth tokens
// authenticate with a Bearer prefix, whereas Personal API Keys are passed raw
// in the Authorization header per Linear's GraphQL API specification.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("linear account probe: missing credential")
	}
	body, err := json.Marshal(map[string]string{"query": viewerOrgQuery})
	if err != nil {
		return nil, err
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultGraphQLEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if input.AuthMethodType == connector.AuthAPIKey {
		req.Header.Set("Authorization", input.AccessToken)
	} else {
		req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	var payload struct {
		Data struct {
			Viewer *struct {
				ID          string `json:"id"`
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
				Email       string `json:"email"`
				AvatarURL   string `json:"avatarUrl"`
			} `json:"viewer"`
			Organization *struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				URLKey string `json:"urlKey"`
			} `json:"organization"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "linear"); err != nil {
		return nil, err
	}
	if payload.Data.Viewer == nil && payload.Data.Organization == nil && len(payload.Errors) > 0 {
		return nil, errors.New("linear account probe: graphql error")
	}

	meta := &connector.AccountMetadata{}
	if v := payload.Data.Viewer; v != nil {
		meta.AccountID = v.ID
		meta.Username = v.DisplayName
		meta.DisplayName = v.Name
		if meta.DisplayName == "" {
			meta.DisplayName = v.DisplayName
		}
		meta.Email = v.Email
		meta.AvatarURL = v.AvatarURL
	}
	if org := payload.Data.Organization; org != nil {
		meta.WorkspaceName = org.Name
		if meta.WorkspaceName == "" {
			meta.WorkspaceName = org.URLKey
		}
	}
	return meta.Normalize(), nil
}
