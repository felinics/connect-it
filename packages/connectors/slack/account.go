package slack

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
	"github.com/felinics/connect-it/packages/core/connector"
)

const defaultAuthTestEndpoint = "https://slack.com/api/auth.test"

// AccountResolver probes Slack's auth.test endpoint for non-sensitive user and
// workspace metadata. Endpoint defaults to https://slack.com/api/auth.test.
type AccountResolver struct {
	Endpoint string
}

// FetchAccount retrieves the authenticated Slack user and workspace metadata.
func (r AccountResolver) FetchAccount(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
	if input.AccessToken == "" {
		return nil, errors.New("slack account probe: missing access token")
	}
	endpoint := accountprobe.ResolveEndpoint(r.Endpoint, defaultAuthTestEndpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+input.AccessToken)
	req.Header.Set("Accept", "application/json")

	var payload struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		UserID string `json:"user_id"`
		User   string `json:"user"`
		TeamID string `json:"team_id"`
		Team   string `json:"team"`
	}
	if err := accountprobe.DoJSON(ctx, input.HTTPClient, req, &payload, "slack"); err != nil {
		return nil, err
	}
	if !payload.OK {
		if payload.Error != "" {
			return nil, fmt.Errorf("slack account probe: %s", payload.Error)
		}
		return nil, errors.New("slack account probe: ok=false")
	}

	accountID := payload.UserID
	if accountID == "" {
		accountID = payload.TeamID
	}
	meta := &connector.AccountMetadata{
		AccountID:     accountID,
		Username:      payload.User,
		WorkspaceName: payload.Team,
	}
	return meta.Normalize(), nil
}
