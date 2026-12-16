// Package accountmeta runs optional connector AccountResolver probes under a
// strict timeout and redirect policy, and handles JSONB encoding and decoding
// for connections.account_metadata.
package accountmeta

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/felinics/connect-it/packages/core/connector"
)

// ProbeTimeout bounds every account metadata probe so connection creation and
// OAuth activation cannot hang on an unresponsive upstream.
const ProbeTimeout = 5 * time.Second

// Probe best-effort fetches non-sensitive account metadata via def.AccountResolver
// and returns normalized JSONB bytes suitable for storage, or nil when the
// connector has no resolver, returns empty metadata, or probing fails.
//
// Probing never returns an error and must never block or roll back connection
// creation or re-authorization. Failures are logged at warn level without
// credentials.
func Probe(
	ctx context.Context,
	hc *http.Client,
	connectionID uuid.UUID,
	def connector.Definition,
	input connector.AccountFetchInput,
) []byte {
	if def.AccountResolver == nil {
		return nil
	}
	probeCtx, cancel := withTimeout(ctx, ProbeTimeout)
	defer cancel()

	input.HTTPClient = hardenedClient(hc)

	meta, err := safeFetch(probeCtx, def.AccountResolver, input)
	if err != nil {
		slog.WarnContext(ctx, "account metadata probe failed",
			slog.String("connection_id", connectionID.String()),
			slog.String("connector_type", string(def.Type)),
			slog.String("auth_method", input.AuthMethod),
			slog.String("error", err.Error()),
		)
		return nil
	}
	encoded, err := Marshal(meta)
	if err != nil {
		slog.WarnContext(ctx, "account metadata encode failed",
			slog.String("connection_id", connectionID.String()),
			slog.String("connector_type", string(def.Type)),
			slog.String("auth_method", input.AuthMethod),
			slog.String("error", err.Error()),
		)
		return nil
	}
	return encoded
}

// Marshal normalizes meta and encodes it as JSONB bytes, returning nil (SQL
// NULL) when meta is nil or has no identifying fields.
func Marshal(meta *connector.AccountMetadata) ([]byte, error) {
	normalized := meta.Normalize()
	if normalized == nil {
		return nil, nil
	}
	return json.Marshal(normalized)
}

// Unmarshal decodes stored JSONB account_metadata into normalized
// AccountMetadata, returning nil when raw is empty, null, invalid, or blank.
func Unmarshal(raw []byte) *connector.AccountMetadata {
	if len(raw) == 0 {
		return nil
	}
	var meta connector.AccountMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil
	}
	return meta.Normalize()
}

func safeFetch(ctx context.Context, resolver connector.AccountResolver, input connector.AccountFetchInput) (meta *connector.AccountMetadata, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			meta = nil
			err = fmt.Errorf("account resolver panicked")
		}
	}()
	return resolver.FetchAccount(ctx, input)
}

func hardenedClient(hc *http.Client) *http.Client {
	var clone http.Client
	if hc != nil {
		clone = *hc
	}
	if clone.Timeout <= 0 || clone.Timeout > ProbeTimeout {
		clone.Timeout = ProbeTimeout
	}
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &clone
}

func withTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}
