package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func createTestSQLiteDB(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	rw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open rw sqlite: %v", err)
	}
	defer rw.Close()

	stmts := []string{
		`PRAGMA foreign_keys = ON;`,
		`CREATE TABLE orgs (id INTEGER PRIMARY KEY, name TEXT NOT NULL);`,
		`CREATE TABLE users (
			id INTEGER PRIMARY KEY,
			org_id INTEGER NOT NULL REFERENCES orgs(id),
			email TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			cpf TEXT NOT NULL
		);`,
		`CREATE TABLE orders (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id),
			amount_cents INTEGER NOT NULL
		);`,
		`CREATE INDEX idx_orders_user ON orders(user_id);`,
		`INSERT INTO orgs VALUES (1, 'Acme Corp');`,
		`INSERT INTO users VALUES (10, 1, 'alice@acme.io', 'bcrypt$secret', '123.456.789-00');`,
		`INSERT INTO users VALUES (11, 1, 'bob@acme.io', 'bcrypt$other', '987.654.321-99');`,
		`INSERT INTO orders VALUES (100, 10, 4900), (101, 10, 12500), (102, 10, 800), (103, 11, 3100);`,
	}
	for _, s := range stmts {
		if _, err := rw.Exec(s); err != nil {
			t.Fatalf("seed sqlite (%s): %v", s, err)
		}
	}
	return path
}

func TestSQLiteReadOnlyIntrospectPaginationPIILineage(t *testing.T) {
	ctx := context.Background()
	dbPath := createTestSQLiteDB(t)

	drv, err := Open(ctx, "sqlite", dbPath, ConnectOpts{})
	if err != nil {
		t.Fatalf("Open sqlite: %v", err)
	}
	defer drv.Close()

	// 1. Strict read-only enforcement
	sq := drv.(*sqliteDriver)
	if _, err := sq.db.ExecContext(ctx, `INSERT INTO orgs VALUES (99, 'Evil')`); err == nil {
		t.Fatal("expected INSERT to fail on read-only sqlite connection")
	}

	// 2. Introspect
	sc, err := drv.Introspect(ctx, nil)
	if err != nil {
		t.Fatalf("Introspect: %v", err)
	}
	if len(sc.Tables) != 3 {
		t.Fatalf("expected 3 tables, got %d", len(sc.Tables))
	}
	if len(sc.Relations) != 2 {
		t.Fatalf("expected 2 relations, got %d: %+v", len(sc.Relations), sc.Relations)
	}

	// 3. Keyset pagination (LIMIT 2 over 4 orders)
	p1, err := drv.PreviewRows(ctx, RowQuery{TableID: "main.orders", PKCol: "id", Limit: 2, MaskPII: true})
	if err != nil {
		t.Fatalf("PreviewRows page 1: %v", err)
	}
	if len(p1.Rows) != 2 || !p1.HasMore || p1.NextCursor == nil {
		t.Fatalf("unexpected page 1: len=%d hasMore=%v cursor=%v", len(p1.Rows), p1.HasMore, p1.NextCursor)
	}
	p2, err := drv.PreviewRows(ctx, RowQuery{TableID: "main.orders", PKCol: "id", Cursor: p1.NextCursor, Limit: 2, MaskPII: true})
	if err != nil {
		t.Fatalf("PreviewRows page 2: %v", err)
	}
	if len(p2.Rows) != 2 || p2.HasMore {
		t.Fatalf("unexpected page 2: len=%d hasMore=%v", len(p2.Rows), p2.HasMore)
	}

	// 4. PII masking
	uPage, err := drv.PreviewRows(ctx, RowQuery{TableID: "main.users", PKCol: "id", Limit: 10, MaskPII: true})
	if err != nil {
		t.Fatalf("PreviewRows users: %v", err)
	}
	if uPage.Rows[0]["password_hash"] != PIIMask || uPage.Rows[0]["cpf"] != PIIMask {
		t.Fatalf("expected password_hash and cpf masked, got %+v", uPage.Rows[0])
	}
	if uPage.Rows[0]["email"] != "alice@acme.io" {
		t.Fatalf("expected email unmasked, got %v", uPage.Rows[0]["email"])
	}

	// 5. FollowFK
	fkPage, err := drv.FollowFK(ctx, "main.users", "id", 10, true)
	if err != nil || len(fkPage.Rows) != 1 {
		t.Fatalf("FollowFK failed: len=%d err=%v", len(fkPage.Rows), err)
	}

	// 6. RecordLineage for user #10 -> org #1 (parent) + 3 orders (children)
	lin, err := drv.RecordLineage(ctx, sc, "main.users", "id", 10, true)
	if err != nil {
		t.Fatalf("RecordLineage: %v", err)
	}
	if lin.RootID != "main.users#10" {
		t.Fatalf("unexpected RootID: %q", lin.RootID)
	}
	// 1 user + 1 org + 3 orders = 5 nodes, 4 edges
	if len(lin.Nodes) != 5 || len(lin.Edges) != 4 {
		t.Fatalf("expected 5 lineage nodes and 4 edges, got %d nodes, %d edges", len(lin.Nodes), len(lin.Edges))
	}
}

func TestDetectEngineAndDSNRewriting(t *testing.T) {
	cases := map[string]string{
		"postgres://u:p@db.internal:5432/app":  "postgres",
		"mysql://u:p@db.internal:3306/app":     "mysql",
		"sqlserver://sa:p@db.internal:1433":    "mssql",
		"oracle://sys:p@db.internal:1521/ORCL": "oracle",
		"C:/data/app.db":                       "sqlite",
	}
	for dsn, want := range cases {
		if got := DetectEngine("", dsn); got != want {
			t.Fatalf("DetectEngine(%q) = %q, want %q", dsn, got, want)
		}
	}

	if got := rewriteDSNHost("postgres://u:p@db.internal:5432/app", "127.0.0.1:54321"); got != "postgres://u:p@127.0.0.1:54321/app" {
		t.Fatalf("rewriteDSNHost url = %q", got)
	}
	if got := rewriteDSNHost("u:p@tcp(db.internal:3306)/app", "127.0.0.1:33061"); got != "u:p@tcp(127.0.0.1:33061)/app" {
		t.Fatalf("rewriteDSNHost mysql = %q", got)
	}
	if got := normalizeMySQLDSN("mysql://u:p@host:3306/mydb?tls=true"); got != "u:p@tcp(host:3306)/mydb?tls=true" {
		t.Fatalf("normalizeMySQLDSN = %q", got)
	}
}
