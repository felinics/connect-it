// Package cloudflare defines the official hosted Cloudflare MCP connector.
package cloudflare

import (
	"time"

	"github.com/felinics/connect-it/packages/core/connector"
)

var Definition = connector.Definition{
	Type:                "cloudflare",
	Name:                "Cloudflare",
	Description:         "Cloudflare network, security and developer platform",
	Categories:          []string{"developer_tools", "infrastructure"},
	HomepageURL:         "https://www.cloudflare.com",
	IconURL:             "https://cdn.simpleicons.org/cloudflare",
	ConfigSchemaVersion: 1,
	AuthMethods: []connector.AuthMethod{
		{
			Key:   "oauth",
			Type:  connector.AuthOAuth2,
			Label: "Cloudflare OAuth",
			OAuth: &connector.OAuthConfig{Mode: connector.OAuthModeMCP},
		},
		{
			Key:   "api_token",
			Type:  connector.AuthAPIKey,
			Label: "API Token",
			CredentialFields: []connector.ConfigField{{
				Key:         "token",
				Label:       "API Token",
				InputType:   connector.InputText,
				Required:    true,
				Secret:      true,
				Description: "Cloudflare user or account API token without Client IP Address Filtering. User tokens require User Details: Read and Account Settings: Read; account tokens require Account Settings: Read, plus the product permissions you need.",
			}},
		},
	},
	Implementation: connector.RemoteMCP{
		Endpoint:       "https://mcp.cloudflare.com/mcp",
		RequestTimeout: 30 * time.Second,
	},
}
