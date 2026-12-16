package accountmeta_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/felinics/connect-it/packages/core/connector"
	"github.com/felinics/connect-it/packages/service/internal/accountmeta"
)

func TestProbeLifecycleAndDegradation(t *testing.T) {
	connID := uuid.New()

	t.Run("nil resolver skips cleanly", func(t *testing.T) {
		raw := accountmeta.Probe(context.Background(), nil, connID, connector.Definition{Type: "stripe"}, connector.AccountFetchInput{})
		if raw != nil {
			t.Fatalf("want nil metadata, got %s", raw)
		}
	})

	t.Run("normalizes and encodes metadata", func(t *testing.T) {
		def := connector.Definition{
			Type: "github",
			AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
				if input.HTTPClient == nil {
					t.Error("expected hardened HTTPClient")
				}
				return &connector.AccountMetadata{
					AccountID:   " 123 ",
					Username:    " alice ",
					DisplayName: " Alice ",
				}, nil
			}),
		}
		raw := accountmeta.Probe(context.Background(), nil, connID, def, connector.AccountFetchInput{
			AuthMethod:     "oauth",
			AuthMethodType: connector.AuthOAuth2,
			AccessToken:    "gho_secret",
		})
		meta := accountmeta.Unmarshal(raw)
		if meta == nil || meta.AccountID != "123" || meta.Username != "alice" || meta.DisplayName != "Alice" {
			t.Fatalf("unexpected decoded metadata: %+v (raw=%s)", meta, raw)
		}
		if strings.Contains(string(raw), "gho_secret") {
			t.Fatalf("raw metadata leaked token: %s", raw)
		}
	})

	t.Run("failure logs structured warn without credentials and returns nil", func(t *testing.T) {
		var logBuf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		def := connector.Definition{
			Type: "github",
			AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
				return nil, errors.New("github account probe: HTTP 500")
			}),
		}
		raw := accountmeta.Probe(context.Background(), nil, connID, def, connector.AccountFetchInput{
			AuthMethod:  "oauth",
			AccessToken: "gho_do_not_log_me",
		})
		if raw != nil {
			t.Fatalf("want nil on probe failure, got %s", raw)
		}
		logged := logBuf.String()
		if !strings.Contains(logged, `"level":"WARN"`) ||
			!strings.Contains(logged, connID.String()) ||
			!strings.Contains(logged, `"connector_type":"github"`) {
			t.Fatalf("expected structured warn log, got: %s", logged)
		}
		if strings.Contains(logged, "gho_do_not_log_me") {
			t.Fatalf("warn log leaked credential: %s", logged)
		}
	})

	t.Run("panic in resolver is recovered and degrades cleanly", func(t *testing.T) {
		def := connector.Definition{
			Type: "example",
			AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
				panic("unexpected resolver panic")
			}),
		}
		if raw := accountmeta.Probe(context.Background(), nil, connID, def, connector.AccountFetchInput{}); raw != nil {
			t.Fatalf("want nil on panic, got %s", raw)
		}
	})

	t.Run("hardened client refuses redirects", func(t *testing.T) {
		var targetHits atomic.Int32
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(target.Close)

		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		t.Cleanup(source.Close)

		def := connector.Definition{
			Type: "redirect_test",
			AccountResolver: connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, source.URL, nil)
				resp, err := input.HTTPClient.Do(req)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusFound {
					t.Errorf("expected 302 without following redirect, got %d", resp.StatusCode)
				}
				return nil, errors.New("redirect refused")
			}),
		}
		_ = accountmeta.Probe(context.Background(), source.Client(), connID, def, connector.AccountFetchInput{})
		if targetHits.Load() != 0 {
			t.Fatalf("redirect target was called %d times, want 0", targetHits.Load())
		}
	})
}

func TestMarshalUnmarshalEdgeCases(t *testing.T) {
	if raw, err := accountmeta.Marshal(nil); err != nil || raw != nil {
		t.Fatalf("Marshal(nil) = %v, %v; want nil, nil", raw, err)
	}
	if raw, err := accountmeta.Marshal(&connector.AccountMetadata{}); err != nil || raw != nil {
		t.Fatalf("Marshal(empty) = %v, %v; want nil, nil", raw, err)
	}
	if accountmeta.Unmarshal(nil) != nil ||
		accountmeta.Unmarshal([]byte(`null`)) != nil ||
		accountmeta.Unmarshal([]byte(`{}`)) != nil ||
		accountmeta.Unmarshal([]byte(`not-json`)) != nil {
		t.Fatal("empty/null/invalid JSONB must unmarshal to nil")
	}
}
