// Package accountprobe provides hardened HTTP helpers shared by connector
// AccountResolver implementations. Outbound probes use a short timeout, never
// follow redirects, bound response reads, and omit upstream bodies and
// credentials from error messages.
package accountprobe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every upstream account metadata probe.
	DefaultTimeout = 5 * time.Second

	maxResponseBytes int64 = 256 << 10
)

// HardenedClient returns a shallow clone of hc that enforces DefaultTimeout
// (when hc has no tighter timeout) and refuses all HTTP redirects so
// credentials can never be forwarded to another origin.
func HardenedClient(hc *http.Client) *http.Client {
	var clone http.Client
	if hc != nil {
		clone = *hc
	}
	if clone.Timeout <= 0 || clone.Timeout > DefaultTimeout {
		clone.Timeout = DefaultTimeout
	}
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &clone
}

// DoJSON executes req with a hardened HTTP client and short timeout, verifies a
// 2xx HTTP status, and decodes the JSON response body into dst. Returned errors
// never include credentials or raw upstream response bodies.
func DoJSON(ctx context.Context, hc *http.Client, req *http.Request, dst any, provider string) error {
	probeCtx, cancel := withTimeout(ctx, DefaultTimeout)
	defer cancel()

	req = req.WithContext(probeCtx)
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}

	resp, err := HardenedClient(hc).Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(probeCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s account probe: request timed out", provider)
		}
		if errors.Is(err, context.Canceled) {
			return fmt.Errorf("%s account probe: request canceled", provider)
		}
		return fmt.Errorf("%s account probe: transport error", provider)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("%s account probe: unexpected redirect (HTTP %d)", provider, resp.StatusCode)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("%s account probe: HTTP %d", provider, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%s account probe: read response failed", provider)
	}
	if int64(len(body)) > maxResponseBytes {
		return fmt.Errorf("%s account probe: response exceeds %d bytes", provider, maxResponseBytes)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("%s account probe: invalid JSON response", provider)
	}
	return nil
}

// ResolveEndpoint returns override when non-empty, otherwise fallback.
func ResolveEndpoint(override, fallback string) string {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed
	}
	return fallback
}

func withTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= timeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}
