package connector

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// AccountMetadata holds non-sensitive identity attributes of a connected
// third-party account or workspace so humans and agents can distinguish
// multiple connections of the same connector type.
//
// Security invariant: AccountMetadata must never contain credentials such as
// access tokens, refresh tokens, or API keys.
type AccountMetadata struct {
	AccountID     string `json:"account_id,omitempty"`
	Username      string `json:"username,omitempty"`
	Email         string `json:"email,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	WorkspaceName string `json:"workspace_name,omitempty"`
	AvatarURL     string `json:"avatar_url,omitempty"`
}

// IsEmpty reports whether every identifying field is blank.
func (m *AccountMetadata) IsEmpty() bool {
	if m == nil {
		return true
	}
	return strings.TrimSpace(m.AccountID) == "" &&
		strings.TrimSpace(m.Username) == "" &&
		strings.TrimSpace(m.Email) == "" &&
		strings.TrimSpace(m.DisplayName) == "" &&
		strings.TrimSpace(m.WorkspaceName) == "" &&
		strings.TrimSpace(m.AvatarURL) == ""
}

// Normalize trims whitespace from all fields, discards non-http(s) avatar URLs,
// and returns nil when no identifying fields remain.
func (m *AccountMetadata) Normalize() *AccountMetadata {
	if m == nil {
		return nil
	}
	normalized := &AccountMetadata{
		AccountID:     strings.TrimSpace(m.AccountID),
		Username:      strings.TrimSpace(m.Username),
		Email:         strings.TrimSpace(m.Email),
		DisplayName:   strings.TrimSpace(m.DisplayName),
		WorkspaceName: strings.TrimSpace(m.WorkspaceName),
		AvatarURL:     sanitizeAvatarURL(m.AvatarURL),
	}
	if normalized.IsEmpty() {
		return nil
	}
	return normalized
}

func sanitizeAvatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	if !strings.EqualFold(parsed.Scheme, "https") && !strings.EqualFold(parsed.Scheme, "http") {
		return ""
	}
	return raw
}

// AccountFetchInput passes the credential and resolved config needed by an
// optional AccountResolver right after a connection is created or re-authorized.
type AccountFetchInput struct {
	// HTTPClient is a hardened HTTP client configured with a short timeout and
	// redirect protection.
	HTTPClient *http.Client
	// AuthMethod is the AuthMethod.Key used by the connection.
	AuthMethod string
	// AuthMethodType is the AuthMethod.Type used by the connection.
	AuthMethodType AuthMethodType
	// AccessToken is the OAuth access token, or for api_key/custom_credential
	// connections the value of the first declared CredentialField.
	AccessToken string
	// Credential holds user-supplied fields for api_key or custom_credential
	// connections. It is nil for OAuth connections.
	Credential map[string]string
	// Config holds resolved administrator config for the connector, if any.
	Config map[string]any
}

// AccountResolver optionally probes a provider for non-sensitive identity
// metadata identifying the connected account or workspace.
type AccountResolver interface {
	FetchAccount(ctx context.Context, input AccountFetchInput) (*AccountMetadata, error)
}

// AccountResolverFunc adapts a function to AccountResolver.
type AccountResolverFunc func(ctx context.Context, input AccountFetchInput) (*AccountMetadata, error)

// FetchAccount calls f(ctx, input). A nil function resolves to (nil, nil).
func (f AccountResolverFunc) FetchAccount(ctx context.Context, input AccountFetchInput) (*AccountMetadata, error) {
	if f == nil {
		return nil, nil
	}
	return f(ctx, input)
}
