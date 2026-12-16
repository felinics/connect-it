package connector_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/felinics/connect-it/packages/core/connector"
)

func TestAccountMetadataJSONAndOmitEmpty(t *testing.T) {
	meta := &connector.AccountMetadata{
		AccountID:     "123456",
		Username:      "felinics-bot",
		Email:         "bot@felinics.dev",
		DisplayName:   "Felinics Bot",
		WorkspaceName: "felinics",
		AvatarURL:     "https://avatars.githubusercontent.com/u/123456",
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal full metadata: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	wantKeys := map[string]string{
		"account_id":     "123456",
		"username":       "felinics-bot",
		"email":          "bot@felinics.dev",
		"display_name":   "Felinics Bot",
		"workspace_name": "felinics",
		"avatar_url":     "https://avatars.githubusercontent.com/u/123456",
	}
	if len(decoded) != len(wantKeys) {
		t.Fatalf("unexpected keys: got %v", decoded)
	}
	for k, want := range wantKeys {
		if decoded[k] != want {
			t.Errorf("field %q = %v, want %q", k, decoded[k], want)
		}
	}

	// Empty struct omits every field.
	emptyRaw, err := json.Marshal(connector.AccountMetadata{})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if string(emptyRaw) != "{}" {
		t.Fatalf("empty struct JSON = %s, want {}", emptyRaw)
	}

	// Partial struct omits unset fields.
	partialRaw, err := json.Marshal(&connector.AccountMetadata{Username: "alice"})
	if err != nil {
		t.Fatalf("marshal partial: %v", err)
	}
	if string(partialRaw) != `{"username":"alice"}` {
		t.Fatalf("partial struct JSON = %s, want {\"username\":\"alice\"}", partialRaw)
	}
}

func TestAccountMetadataZeroSecretGuarantee(t *testing.T) {
	typ := reflect.TypeOf(connector.AccountMetadata{})
	forbidden := []string{"token", "secret", "password", "api_key", "apikey", "credential", "authorization"}
	for i := range typ.NumField() {
		field := typ.Field(i)
		name := strings.ToLower(field.Name)
		tag := strings.ToLower(field.Tag.Get("json"))
		for _, bad := range forbidden {
			if strings.Contains(name, bad) || strings.Contains(tag, bad) {
				t.Fatalf("AccountMetadata field %s (%q) must not hold sensitive term %q", field.Name, tag, bad)
			}
		}
	}

	// Unknown credential fields in JSON input must be ignored on unmarshal and
	// never survive round-tripping.
	input := `{
		"account_id": "42",
		"username": "alice",
		"access_token": "gho_super_secret",
		"refresh_token": "ghr_super_secret",
		"api_key": "sk_live_secret"
	}`
	var meta connector.AccountMetadata
	if err := json.Unmarshal([]byte(input), &meta); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := json.Marshal(&meta)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, secret := range []string{"gho_super_secret", "ghr_super_secret", "sk_live_secret", "access_token", "refresh_token", "api_key"} {
		if strings.Contains(string(out), secret) {
			t.Fatalf("round-tripped JSON leaked %q: %s", secret, out)
		}
	}
}

func TestAccountMetadataNormalizeAndIsEmpty(t *testing.T) {
	var nilMeta *connector.AccountMetadata
	if !nilMeta.IsEmpty() || nilMeta.Normalize() != nil {
		t.Fatal("nil metadata should be empty and normalize to nil")
	}

	blank := &connector.AccountMetadata{
		AccountID: "   ",
		Username:  "\t\n",
	}
	if !blank.IsEmpty() || blank.Normalize() != nil {
		t.Fatal("whitespace-only metadata should normalize to nil")
	}

	// Unsafe avatar URLs are dropped; if no other fields exist, result becomes nil.
	unsafeOnly := &connector.AccountMetadata{AvatarURL: "javascript:alert(1)"}
	if unsafeOnly.Normalize() != nil {
		t.Fatalf("unsafe-only avatar should normalize to nil, got %+v", unsafeOnly.Normalize())
	}

	withUserInfo := &connector.AccountMetadata{
		Username:  "  alice  ",
		AvatarURL: "https://user:pass@example.com/a.png",
	}
	norm := withUserInfo.Normalize()
	if norm == nil || norm.Username != "alice" || norm.AvatarURL != "" {
		t.Fatalf("unexpected normalized metadata: %+v", norm)
	}

	valid := &connector.AccountMetadata{
		AccountID:     " 1 ",
		Username:      " alice ",
		Email:         " alice@example.com ",
		DisplayName:   " Alice ",
		WorkspaceName: " Acme ",
		AvatarURL:     " https://cdn.example.com/a.png ",
	}
	norm = valid.Normalize()
	if norm == nil ||
		norm.AccountID != "1" ||
		norm.Username != "alice" ||
		norm.Email != "alice@example.com" ||
		norm.DisplayName != "Alice" ||
		norm.WorkspaceName != "Acme" ||
		norm.AvatarURL != "https://cdn.example.com/a.png" {
		t.Fatalf("unexpected normalized valid metadata: %+v", norm)
	}
}

func TestAccountResolverFunc(t *testing.T) {
	var nilFn connector.AccountResolverFunc
	meta, err := nilFn.FetchAccount(context.Background(), connector.AccountFetchInput{})
	if err != nil || meta != nil {
		t.Fatalf("nil resolver func: meta=%+v err=%v", meta, err)
	}

	fn := connector.AccountResolverFunc(func(ctx context.Context, input connector.AccountFetchInput) (*connector.AccountMetadata, error) {
		return &connector.AccountMetadata{Username: input.AuthMethod}, nil
	})
	meta, err = fn.FetchAccount(context.Background(), connector.AccountFetchInput{AuthMethod: "oauth"})
	if err != nil || meta == nil || meta.Username != "oauth" {
		t.Fatalf("resolver func: meta=%+v err=%v", meta, err)
	}
}
