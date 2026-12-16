package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/felinics/connect-it/packages/service/store"
	"github.com/felinics/connect-it/packages/service/testutil"
)

func TestConnectionCRUDAndForUpdate(t *testing.T) {
	pool := testutil.NewDB(t)
	q := store.New(pool)
	ctx := context.Background()

	id := uuid.New()
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	alias := "gh-main"
	row, err := q.CreateConnection(ctx, store.CreateConnectionParams{
		ID: id, ConnectorType: "github", Alias: &alias, AuthMethod: "oauth",
		Credential: []byte{1}, SecretKeyVersion: 1, Scopes: []string{"repo"},
		Status: "active", AccessTokenExpiresAt: &exp,
	})
	if err != nil || row.Alias == nil || *row.Alias != "gh-main" || row.AccessTokenExpiresAt == nil {
		t.Fatalf("create: %+v err=%v", row, err)
	}

	// Aliases are no longer unique: duplicates and empty aliases are both allowed.
	if _, err := q.CreateConnection(ctx, store.CreateConnectionParams{
		ID: uuid.New(), ConnectorType: "github", Alias: &alias, AuthMethod: "oauth",
		Credential: []byte{1}, SecretKeyVersion: 1, Scopes: []string{}, Status: "active",
	}); err != nil {
		t.Fatalf("a duplicate alias should be allowed: %v", err)
	}
	if _, err := q.CreateConnection(ctx, store.CreateConnectionParams{
		ID: uuid.New(), ConnectorType: "github", Alias: nil, AuthMethod: "oauth",
		Credential: []byte{1}, SecretKeyVersion: 1, Scopes: []string{}, Status: "pending",
	}); err != nil {
		t.Fatalf("an empty alias should be allowed: %v", err)
	}

	// BeginTx + FOR UPDATE
	tx, qtx, err := q.BeginTx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	locked, err := qtx.GetConnectionForUpdate(ctx, id)
	if err != nil || locked.ID != id {
		t.Fatalf("for update: %+v err=%v", locked, err)
	}
	if err := qtx.UpdateConnectionStatus(ctx, store.UpdateConnectionStatusParams{
		ID: id, Status: "reauth_required",
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := q.GetConnection(ctx, id)
	if got.Status != "reauth_required" {
		t.Fatalf("the transactional update did not take effect: %+v", got)
	}

	if n, _ := q.DeleteConnection(ctx, id); n != 1 {
		t.Fatal("the delete should affect 1 row")
	}
	_ = alias
	if _, err := q.GetConnection(ctx, id); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("after delete it should yield ErrNoRows: %v", err)
	}
}

func TestBeginTxWithoutPool(t *testing.T) {
	// A Queries built from a nil DBTX cannot start transactions.
	q := store.New(nil)
	if _, _, err := q.BeginTx(context.Background()); !errors.Is(err, store.ErrNoTransactions) {
		t.Fatalf("expected ErrNoTransactions, got %v", err)
	}
}

func TestConnectionAccountMetadataPersistence(t *testing.T) {
	pool := testutil.NewDB(t)
	q := store.New(pool)
	ctx := context.Background()

	id := uuid.New()
	row, err := q.CreateConnection(ctx, store.CreateConnectionParams{
		ID: id, ConnectorType: "github", AuthMethod: "oauth",
		Credential: []byte{1}, SecretKeyVersion: 1, Scopes: []string{"read:user"},
		Status: "pending", AccountMetadata: nil,
	})
	if err != nil {
		t.Fatalf("CreateConnection(nil metadata): %v", err)
	}
	if row.AccountMetadata != nil {
		t.Fatalf("expected nil account_metadata, got %s", row.AccountMetadata)
	}

	// Activate with non-null account metadata stores JSONB.
	if err := q.ActivateOAuthConnection(ctx, store.ActivateOAuthConnectionParams{
		ID: id, Credential: []byte{2}, SecretKeyVersion: 1,
		AccountMetadata: []byte(`{"account_id":"1","username":"alice"}`),
	}); err != nil {
		t.Fatalf("ActivateOAuthConnection(with metadata): %v", err)
	}
	got, err := q.GetConnection(ctx, id)
	if err != nil || len(got.AccountMetadata) == 0 {
		t.Fatalf("expected stored account_metadata, got=%+v err=%v", got, err)
	}

	// Re-activating with nil metadata preserves prior account_metadata via COALESCE.
	if err := q.ActivateOAuthConnection(ctx, store.ActivateOAuthConnectionParams{
		ID: id, Credential: []byte{3}, SecretKeyVersion: 1,
		AccountMetadata: nil,
	}); err != nil {
		t.Fatalf("ActivateOAuthConnection(nil metadata): %v", err)
	}
	preserved, err := q.GetConnection(ctx, id)
	if err != nil || string(preserved.AccountMetadata) != string(got.AccountMetadata) {
		t.Fatalf("expected preserved account_metadata=%s, got=%s err=%v", got.AccountMetadata, preserved.AccountMetadata, err)
	}

	// Re-activating with new metadata overwrites it.
	if err := q.ActivateOAuthConnection(ctx, store.ActivateOAuthConnectionParams{
		ID: id, Credential: []byte{4}, SecretKeyVersion: 1,
		AccountMetadata: []byte(`{"account_id":"2","username":"bob"}`),
	}); err != nil {
		t.Fatalf("ActivateOAuthConnection(updated metadata): %v", err)
	}
	updated, err := q.GetConnection(ctx, id)
	if err != nil || string(updated.AccountMetadata) == string(got.AccountMetadata) {
		t.Fatalf("expected updated account_metadata, got=%s err=%v", updated.AccountMetadata, err)
	}

	// Direct update supports clearing back to NULL.
	if err := q.UpdateConnectionAccountMetadata(ctx, store.UpdateConnectionAccountMetadataParams{
		ID: id, AccountMetadata: nil,
	}); err != nil {
		t.Fatalf("UpdateConnectionAccountMetadata(nil): %v", err)
	}
	cleared, err := q.GetConnection(ctx, id)
	if err != nil || cleared.AccountMetadata != nil {
		t.Fatalf("expected NULL account_metadata after clear, got=%s err=%v", cleared.AccountMetadata, err)
	}
}
