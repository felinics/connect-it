package accountprobe_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/felinics/connect-it/packages/connectors/internal/accountprobe"
)

func TestDoJSONRefusesCrossOriginRedirects(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	t.Cleanup(source.Close)

	req, err := http.NewRequest(http.MethodGet, source.URL+"/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer top-secret-token")

	var dst map[string]any
	err = accountprobe.DoJSON(context.Background(), source.Client(), req, &dst, "example")
	if err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("expected redirect error, got %v", err)
	}
	if strings.Contains(err.Error(), "top-secret-token") {
		t.Fatalf("error leaked credential: %v", err)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests, want 0", targetHits.Load())
	}
}

func TestDoJSONSanitizesErrorsAndEnforcesLimits(t *testing.T) {
	t.Run("non-2xx hides upstream body and token", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"bad token secret-body-leak"}`))
		}))
		t.Cleanup(srv.Close)

		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		req.Header.Set("Authorization", "Bearer secret-header-token")
		var dst map[string]any
		err := accountprobe.DoJSON(context.Background(), srv.Client(), req, &dst, "example")
		if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
			t.Fatalf("expected HTTP 401 error, got %v", err)
		}
		if strings.Contains(err.Error(), "secret-body-leak") || strings.Contains(err.Error(), "secret-header-token") {
			t.Fatalf("error leaked sensitive data: %v", err)
		}
	})

	t.Run("respects caller timeout", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(release)
			srv.Close()
		})

		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		var dst map[string]any
		err := accountprobe.DoJSON(ctx, srv.Client(), req, &dst, "example")
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected timeout error, got %v", err)
		}
	})

	t.Run("rejects oversized body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":"` + strings.Repeat("a", 300<<10) + `"}`))
		}))
		t.Cleanup(srv.Close)

		req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
		var dst map[string]any
		err := accountprobe.DoJSON(context.Background(), srv.Client(), req, &dst, "example")
		if err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size limit error, got %v", err)
		}
	})
}
