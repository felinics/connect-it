package testutil

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/felinics/connect-it/packages/service/store"
)

// MemDB is a lightweight in-memory implementation of store.DBTX (and
// store.Queries transactions) for fast unit tests that do not require an
// external PostgreSQL instance.
type MemDB struct {
	mu          sync.Mutex
	connections map[uuid.UUID]store.Connection
	authzs      map[uuid.UUID]store.OauthAuthorization
	configs     map[string]store.ConnectorConfig
	settings    map[string]bool
	tokens      map[string]store.ApiToken
	admin       *store.AdminAccount
}

// NewMemQueries returns a *store.Queries backed by an in-memory MemDB.
func NewMemQueries() (*store.Queries, *MemDB) {
	db := &MemDB{
		connections: map[uuid.UUID]store.Connection{},
		authzs:      map[uuid.UUID]store.OauthAuthorization{},
		configs:     map[string]store.ConnectorConfig{},
		settings:    map[string]bool{},
		tokens:      map[string]store.ApiToken{},
	}
	return store.New(db), db
}

// Begin implements the store.beginner interface so Queries.BeginTx works.
func (m *MemDB) Begin(ctx context.Context) (pgx.Tx, error) {
	return &memTx{db: m}, nil
}

func (m *MemDB) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	name := queryName(sql)
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	switch name {
	case "ExpireOAuthAuthorizations":
		for id, a := range m.authzs {
			if (a.Status == "pending" && a.ExpiresAt.Before(now)) ||
				(a.Status == "processing" && a.ExpiresAt.Before(now.Add(-time.Minute))) {
				delete(m.authzs, id)
				if c, ok := m.connections[a.ConnectionID]; ok && c.Status == "pending" {
					c.Status = "authorization_failed"
					c.UpdatedAt = now
					m.connections[a.ConnectionID] = c
				}
			}
		}
		return pgconn.NewCommandTag("UPDATE 0"), nil

	case "ActivateOAuthConnection":
		id := args[0].(uuid.UUID)
		c, ok := m.connections[id]
		if !ok {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		c.Credential = cloneBytes(args[1].([]byte))
		c.SecretKeyVersion = args[2].(int32)
		c.Status = "active"
		c.AccessTokenExpiresAt = args[3].(*time.Time)
		c.OauthClientID = args[4].(*uuid.UUID)
		if meta, _ := args[5].([]byte); meta != nil {
			c.AccountMetadata = cloneBytes(meta)
		}
		c.UpdatedAt = now
		m.connections[id] = c
		return pgconn.NewCommandTag("UPDATE 1"), nil

	case "UpdateConnectionAccountMetadata":
		id := args[0].(uuid.UUID)
		c, ok := m.connections[id]
		if !ok {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		c.AccountMetadata = cloneBytes(args[1].([]byte))
		c.UpdatedAt = now
		m.connections[id] = c
		return pgconn.NewCommandTag("UPDATE 1"), nil

	case "UpdateConnectionStatus":
		id := args[0].(uuid.UUID)
		c, ok := m.connections[id]
		if !ok {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		c.Status = args[1].(string)
		c.UpdatedAt = now
		m.connections[id] = c
		return pgconn.NewCommandTag("UPDATE 1"), nil

	case "MarkPendingConnectionAuthorizationFailed":
		id := args[0].(uuid.UUID)
		if c, ok := m.connections[id]; ok && c.Status == "pending" {
			c.Status = "authorization_failed"
			c.UpdatedAt = now
			m.connections[id] = c
			return pgconn.NewCommandTag("UPDATE 1"), nil
		}
		return pgconn.NewCommandTag("UPDATE 0"), nil

	case "DeleteConnection":
		id := args[0].(uuid.UUID)
		if _, ok := m.connections[id]; ok {
			delete(m.connections, id)
			return pgconn.NewCommandTag("DELETE 1"), nil
		}
		return pgconn.NewCommandTag("DELETE 0"), nil

	case "DeleteClaimedOAuthAuthorization":
		id := args[0].(uuid.UUID)
		if a, ok := m.authzs[id]; ok && a.Status == "processing" {
			delete(m.authzs, id)
			return pgconn.NewCommandTag("DELETE 1"), nil
		}
		return pgconn.NewCommandTag("DELETE 0"), nil

	case "SupersedeOpenOAuthAuthorizations":
		connID := args[0].(uuid.UUID)
		for id, a := range m.authzs {
			if a.ConnectionID == connID && (a.Status == "pending" || a.Status == "processing") {
				delete(m.authzs, id)
			}
		}
		return pgconn.NewCommandTag("DELETE 0"), nil

	case "InsertAPIToken":
		tok := store.ApiToken{
			ID:        args[0].(uuid.UUID),
			Name:      args[1].(string),
			TokenHash: args[2].(string),
			CreatedAt: now,
		}
		m.tokens[tok.TokenHash] = tok
		return pgconn.NewCommandTag("INSERT 1"), nil

	case "InsertAdminAccountIfAbsent":
		if m.admin != nil {
			return pgconn.NewCommandTag("INSERT 0"), nil
		}
		m.admin = &store.AdminAccount{
			ID:           1,
			Username:     args[0].(string),
			PasswordHash: args[1].(string),
			UpdatedAt:    now,
		}
		return pgconn.NewCommandTag("INSERT 1"), nil

	default:
		return pgconn.CommandTag{}, fmt.Errorf("testutil.MemDB: unsupported Exec query %q", name)
	}
}

func (m *MemDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	name := queryName(sql)
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now().UTC()
	switch name {
	case "CreateConnection":
		c := store.Connection{
			ID:                   args[0].(uuid.UUID),
			ConnectorType:        args[1].(string),
			Alias:                args[2].(*string),
			AuthMethod:           args[3].(string),
			Credential:           cloneBytes(args[4].([]byte)),
			SecretKeyVersion:     args[5].(int32),
			Profile:              []byte(`{}`),
			Scopes:               args[6].([]string),
			Status:               args[7].(string),
			AccessTokenExpiresAt: args[8].(*time.Time),
			AccountMetadata:      cloneBytes(args[9].([]byte)),
			CreatedAt:            now,
			UpdatedAt:            now,
		}
		m.connections[c.ID] = c
		return connectionRow(c)

	case "GetConnection", "GetConnectionForUpdate":
		id := args[0].(uuid.UUID)
		c, ok := m.connections[id]
		if !ok {
			return errRow{err: pgx.ErrNoRows}
		}
		return connectionRow(c)

	case "GetConnectorEnabled":
		enabled, ok := m.settings[args[0].(string)]
		if !ok {
			return errRow{err: pgx.ErrNoRows}
		}
		return memRow{scan: func(dest ...any) error {
			*dest[0].(*bool) = enabled
			return nil
		}}

	case "GetConnectorConfig":
		cfg, ok := m.configs[args[0].(string)]
		if !ok {
			return errRow{err: pgx.ErrNoRows}
		}
		return configRow(cfg)

	case "UpsertConnectorConfig":
		ct := args[0].(string)
		createdAt := now
		if prev, ok := m.configs[ct]; ok {
			createdAt = prev.CreatedAt
		}
		cfg := store.ConnectorConfig{
			ConnectorType:       ct,
			ConfigSchemaVersion: args[1].(int32),
			PublicConfig:        cloneBytes(args[2].([]byte)),
			SecretConfig:        cloneBytes(args[3].([]byte)),
			SecretKeyVersion:    args[4].(int32),
			CreatedAt:           createdAt,
			UpdatedAt:           now,
		}
		m.configs[ct] = cfg
		return configRow(cfg)

	case "CreateOAuthAuthorization":
		a := store.OauthAuthorization{
			ID:               args[0].(uuid.UUID),
			ConnectorType:    args[1].(string),
			StateHash:        args[2].(string),
			PkceVerifier:     cloneBytes(args[3].([]byte)),
			SecretKeyVersion: args[4].(int32),
			AuthMethod:       args[5].(string),
			ConnectionID:     args[6].(uuid.UUID),
			OauthClientID:    args[7].(*uuid.UUID),
			Status:           "pending",
			ExpiresAt:        args[8].(time.Time),
			CreatedAt:        now,
		}
		m.authzs[a.ID] = a
		return authzRow(a)

	case "ClaimOAuthAuthorization":
		hash := args[0].(string)
		for id, a := range m.authzs {
			if a.StateHash == hash && a.Status == "pending" && !a.ExpiresAt.Before(now) {
				a.Status = "processing"
				m.authzs[id] = a
				return authzRow(a)
			}
		}
		return errRow{err: pgx.ErrNoRows}

	case "GetAPITokenByHash":
		tok, ok := m.tokens[args[0].(string)]
		if !ok || tok.RevokedAt != nil {
			return errRow{err: pgx.ErrNoRows}
		}
		return memRow{scan: func(dest ...any) error {
			*dest[0].(*uuid.UUID) = tok.ID
			*dest[1].(*string) = tok.Name
			*dest[2].(*string) = tok.TokenHash
			*dest[3].(*time.Time) = tok.CreatedAt
			*dest[4].(**time.Time) = tok.RevokedAt
			return nil
		}}

	case "GetAdminAccount":
		if m.admin == nil {
			return errRow{err: pgx.ErrNoRows}
		}
		acct := *m.admin
		return memRow{scan: func(dest ...any) error {
			*dest[0].(*int32) = acct.ID
			*dest[1].(*string) = acct.Username
			*dest[2].(*string) = acct.PasswordHash
			*dest[3].(*time.Time) = acct.UpdatedAt
			return nil
		}}

	default:
		return errRow{err: fmt.Errorf("testutil.MemDB: unsupported QueryRow query %q", name)}
	}
}

func (m *MemDB) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	name := queryName(sql)
	m.mu.Lock()
	defer m.mu.Unlock()

	switch name {
	case "ListConnections":
		items := make([]store.Connection, 0, len(m.connections))
		for _, c := range m.connections {
			items = append(items, c)
		}
		sort.Slice(items, func(i, j int) bool {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		})
		rows := make([]func(dest ...any) error, len(items))
		for i, c := range items {
			row := connectionRow(c)
			rows[i] = row.scan
		}
		return &memRows{rows: rows, idx: -1}, nil
	default:
		return nil, fmt.Errorf("testutil.MemDB: unsupported Query %q", name)
	}
}

type memTx struct {
	pgx.Tx
	db *MemDB
}

func (t *memTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return t.db.Exec(ctx, sql, args...)
}
func (t *memTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return t.db.Query(ctx, sql, args...)
}
func (t *memTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return t.db.QueryRow(ctx, sql, args...)
}
func (t *memTx) Commit(ctx context.Context) error   { return nil }
func (t *memTx) Rollback(ctx context.Context) error { return nil }

type memRow struct {
	scan func(dest ...any) error
}

func (r memRow) Scan(dest ...any) error { return r.scan(dest...) }

type errRow struct{ err error }

func (r errRow) Scan(...any) error { return r.err }

type memRows struct {
	pgx.Rows
	rows []func(dest ...any) error
	idx  int
}

func (r *memRows) Next() bool {
	r.idx++
	return r.idx < len(r.rows)
}
func (r *memRows) Scan(dest ...any) error { return r.rows[r.idx](dest...) }
func (r *memRows) Close()                 {}
func (r *memRows) Err() error             { return nil }

func connectionRow(c store.Connection) memRow {
	return memRow{scan: func(dest ...any) error {
		*dest[0].(*uuid.UUID) = c.ID
		*dest[1].(*string) = c.ConnectorType
		*dest[2].(**string) = c.Alias
		*dest[3].(*string) = c.AuthMethod
		*dest[4].(*[]byte) = cloneBytes(c.Credential)
		*dest[5].(*int32) = c.SecretKeyVersion
		*dest[6].(*[]byte) = cloneBytes(c.Profile)
		*dest[7].(*[]string) = c.Scopes
		*dest[8].(*string) = c.Status
		*dest[9].(**time.Time) = c.AccessTokenExpiresAt
		*dest[10].(**uuid.UUID) = c.OauthClientID
		*dest[11].(*time.Time) = c.CreatedAt
		*dest[12].(*time.Time) = c.UpdatedAt
		*dest[13].(*[]byte) = cloneBytes(c.AccountMetadata)
		return nil
	}}
}

func configRow(cfg store.ConnectorConfig) memRow {
	return memRow{scan: func(dest ...any) error {
		*dest[0].(*string) = cfg.ConnectorType
		*dest[1].(*int32) = cfg.ConfigSchemaVersion
		*dest[2].(*[]byte) = cloneBytes(cfg.PublicConfig)
		*dest[3].(*[]byte) = cloneBytes(cfg.SecretConfig)
		*dest[4].(*int32) = cfg.SecretKeyVersion
		*dest[5].(*time.Time) = cfg.CreatedAt
		*dest[6].(*time.Time) = cfg.UpdatedAt
		return nil
	}}
}

func authzRow(a store.OauthAuthorization) memRow {
	return memRow{scan: func(dest ...any) error {
		*dest[0].(*uuid.UUID) = a.ID
		*dest[1].(*string) = a.ConnectorType
		*dest[2].(*string) = a.StateHash
		*dest[3].(*[]byte) = cloneBytes(a.PkceVerifier)
		*dest[4].(*int32) = a.SecretKeyVersion
		*dest[5].(*string) = a.AuthMethod
		*dest[6].(*uuid.UUID) = a.ConnectionID
		*dest[7].(**uuid.UUID) = a.OauthClientID
		*dest[8].(*string) = a.Status
		*dest[9].(*time.Time) = a.ExpiresAt
		*dest[10].(*time.Time) = a.CreatedAt
		return nil
	}}
}

func cloneBytes(in []byte) []byte {
	if in == nil {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

func queryName(sql string) string {
	line, _, _ := strings.Cut(sql, "\n")
	line = strings.TrimPrefix(strings.TrimSpace(line), "-- name:")
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
