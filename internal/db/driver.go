package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"
	"time"

	"relate/internal/schema"
)

const DefaultQueryTimeout = 5 * time.Second

// ConnectOpts configures read-only connection behavior and optional SSH tunneling.
type ConnectOpts struct {
	Timeout time.Duration `json:"timeout,omitempty"`
	SSH     *SSHConfig    `json:"ssh,omitempty"`
}

// RowQuery requests a keyset-paginated read-only preview of rows from a table.
type RowQuery struct {
	TableID   string `json:"tableId"`
	PKCol     string `json:"pkCol,omitempty"`
	Cursor    any    `json:"cursor,omitempty"`
	FilterCol string `json:"filterCol,omitempty"`
	FilterVal string `json:"filterVal,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	MaskPII   bool   `json:"maskPii"`
}

// RowPage is a paginated result of read-only rows.
type RowPage struct {
	TableID    string           `json:"tableId"`
	Columns    []string         `json:"columns"`
	Rows       []map[string]any `json:"rows"`
	NextCursor any              `json:"nextCursor,omitempty"`
	HasMore    bool             `json:"hasMore"`
	MaskedCols []string         `json:"maskedCols,omitempty"`
}

// Introspector is the unified read-only interface implemented by all 5 SQL engines.
type Introspector interface {
	Engine() string
	Connect(ctx context.Context, dsn string, opts ConnectOpts) error
	Close() error
	Introspect(ctx context.Context, schemas []string) (schema.DatabaseSchema, error)
	PreviewRows(ctx context.Context, req RowQuery) (RowPage, error)
	FollowFK(ctx context.Context, tableID, col string, val any, maskPII bool) (RowPage, error)
	RecordLineage(ctx context.Context, dbSchema schema.DatabaseSchema, tableID, pkCol string, pkVal any, maskPII bool) (schema.LineageGraph, error)
}

// DetectEngine infers the SQL engine name from a DSN prefix when engine is omitted.
func DetectEngine(engine, dsn string) string {
	e := strings.ToLower(strings.TrimSpace(engine))
	if e != "" {
		switch e {
		case "pg", "postgresql":
			return "postgres"
		case "mariadb":
			return "mysql"
		case "sqlite3":
			return "sqlite"
		case "sqlserver", "sql-server":
			return "mssql"
		case "oci", "ora":
			return "oracle"
		case "nun", "nun-db", "nundb":
			return "nundb"
		default:
			return e
		}
	}
	low := strings.ToLower(strings.TrimSpace(dsn))
	switch {
	case strings.HasPrefix(low, "postgres://") || strings.HasPrefix(low, "postgresql://"):
		return "postgres"
	case strings.HasPrefix(low, "mysql://") || strings.Contains(low, "@tcp("):
		return "mysql"
	case strings.HasPrefix(low, "sqlserver://"):
		return "mssql"
	case strings.HasPrefix(low, "oracle://"):
		return "oracle"
	case strings.HasPrefix(low, "nundb://") || strings.HasPrefix(low, "nundb+http://") || strings.HasPrefix(low, "nundb+https://"):
		return "nundb"
	case strings.HasPrefix(low, "sqlite://") || strings.HasPrefix(low, "file:") || strings.HasSuffix(low, ".db") || strings.HasSuffix(low, ".sqlite") || low == ":memory:":
		return "sqlite"
	default:
		return ""
	}
}

// Open instantiates and connects a read-only Introspector for the requested engine.
func Open(ctx context.Context, engine, dsn string, opts ConnectOpts) (Introspector, error) {
	eng := DetectEngine(engine, dsn)
	var drv Introspector
	switch eng {
	case "postgres":
		drv = &postgresDriver{}
	case "mysql":
		drv = &mysqlDriver{}
	case "sqlite":
		drv = &sqliteDriver{}
	case "mssql":
		drv = &mssqlDriver{}
	case "oracle":
		drv = &oracleDriver{}
	case "nundb":
		drv = &nundbDriver{}
	default:
		return nil, fmt.Errorf("unsupported database engine %q", engine)
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultQueryTimeout
	}
	if err := drv.Connect(ctx, dsn, opts); err != nil {
		return nil, err
	}
	return drv, nil
}

// rewriteDSNHost replaces the host:port of a URL-style DSN when routing through an SSH tunnel.
func rewriteDSNHost(dsn, localAddr string) string {
	u, err := url.Parse(dsn)
	if err == nil && u.Host != "" {
		u.Host = localAddr
		return u.String()
	}
	// MySQL tcp(host:port) syntax
	if idx := strings.Index(dsn, "tcp("); idx >= 0 {
		if end := strings.IndexByte(dsn[idx:], ')'); end > 0 {
			return dsn[:idx+4] + localAddr + dsn[idx+end:]
		}
	}
	return dsn
}

// dialectHooks customize SQL syntax per engine for shared read-only row preview & lineage queries.
type dialectHooks struct {
	quoteIdent  func(string) string
	placeholder func(idx int) string
	limitSQL    func(query string, limit int) string
	useSchema   bool
}

type sqlBase struct {
	db      *sql.DB
	tunnel  *SSHTunnel
	timeout time.Duration
	dialect dialectHooks
}

func (b *sqlBase) Close() error {
	var err error
	if b.db != nil {
		err = b.db.Close()
	}
	if b.tunnel != nil {
		_ = b.tunnel.Close()
	}
	return err
}

func (b *sqlBase) queryCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	t := b.timeout
	if t <= 0 {
		t = DefaultQueryTimeout
	}
	return context.WithTimeout(ctx, t)
}

func (b *sqlBase) formatTableRef(tableID string) (string, error) {
	sc, tbl := splitTableID(tableID)
	if !isSafeIdent(tbl) || (sc != "" && !isSafeIdent(sc)) {
		return "", fmt.Errorf("invalid table identifier %q", tableID)
	}
	if !b.dialect.useSchema || sc == "" {
		return b.dialect.quoteIdent(tbl), nil
	}
	return b.dialect.quoteIdent(sc) + "." + b.dialect.quoteIdent(tbl), nil
}

func (b *sqlBase) PreviewRows(ctx context.Context, req RowQuery) (RowPage, error) {
	qctx, cancel := b.queryCtx(ctx)
	defer cancel()

	tblRef, err := b.formatTableRef(req.TableID)
	if err != nil {
		return RowPage{}, err
	}
	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	var where []string
	var args []any
	argIdx := 1

	if req.Cursor != nil && req.PKCol != "" {
		if !isSafeIdent(req.PKCol) {
			return RowPage{}, fmt.Errorf("invalid pk column %q", req.PKCol)
		}
		where = append(where, fmt.Sprintf("%s > %s", b.dialect.quoteIdent(req.PKCol), b.dialect.placeholder(argIdx)))
		args = append(args, req.Cursor)
		argIdx++
	}
	if req.FilterCol != "" && req.FilterVal != "" {
		if !isSafeIdent(req.FilterCol) {
			return RowPage{}, fmt.Errorf("invalid filter column %q", req.FilterCol)
		}
		where = append(where, fmt.Sprintf("%s = %s", b.dialect.quoteIdent(req.FilterCol), b.dialect.placeholder(argIdx)))
		args = append(args, req.FilterVal)
		argIdx++
	}

	query := "SELECT * FROM " + tblRef
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	if req.PKCol != "" && isSafeIdent(req.PKCol) {
		query += " ORDER BY " + b.dialect.quoteIdent(req.PKCol) + " ASC"
	}
	// Fetch limit+1 to detect HasMore without COUNT(*).
	query = b.dialect.limitSQL(query, limit+1)

	cols, rows, err := b.execReadOnlyRows(qctx, query, args...)
	if err != nil {
		return RowPage{}, err
	}

	hasMore := false
	if len(rows) > limit {
		hasMore = true
		rows = rows[:limit]
	}

	var nextCursor any
	if hasMore && len(rows) > 0 && req.PKCol != "" {
		nextCursor = rows[len(rows)-1][req.PKCol]
	}
	masked := MaskRows(cols, rows, req.MaskPII)

	return RowPage{
		TableID:    req.TableID,
		Columns:    cols,
		Rows:       rows,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		MaskedCols: masked,
	}, nil
}

func (b *sqlBase) FollowFK(ctx context.Context, tableID, col string, val any, maskPII bool) (RowPage, error) {
	qctx, cancel := b.queryCtx(ctx)
	defer cancel()

	tblRef, err := b.formatTableRef(tableID)
	if err != nil {
		return RowPage{}, err
	}
	if !isSafeIdent(col) {
		return RowPage{}, fmt.Errorf("invalid column %q", col)
	}
	query := fmt.Sprintf("SELECT * FROM %s WHERE %s = %s", tblRef, b.dialect.quoteIdent(col), b.dialect.placeholder(1))
	query = b.dialect.limitSQL(query, 50)
	cols, rows, err := b.execReadOnlyRows(qctx, query, val)
	if err != nil {
		return RowPage{}, err
	}
	masked := MaskRows(cols, rows, maskPII)
	return RowPage{
		TableID:    tableID,
		Columns:    cols,
		Rows:       rows,
		MaskedCols: masked,
	}, nil
}

func (b *sqlBase) RecordLineage(ctx context.Context, dbSchema schema.DatabaseSchema, tableID, pkCol string, pkVal any, maskPII bool) (schema.LineageGraph, error) {
	rootPage, err := b.FollowFK(ctx, tableID, pkCol, pkVal, maskPII)
	if err != nil {
		return schema.LineageGraph{}, err
	}
	if len(rootPage.Rows) == 0 {
		return schema.LineageGraph{}, fmt.Errorf("record %s.%s=%v not found", tableID, pkCol, pkVal)
	}

	rootNodeID := fmt.Sprintf("%s#%v", tableID, pkVal)
	graph := schema.LineageGraph{
		RootID: rootNodeID,
		Nodes: []schema.LineageNode{{
			ID:      rootNodeID,
			TableID: tableID,
			PKCol:   pkCol,
			PKVal:   pkVal,
			Preview: compactPreview(rootPage.Rows[0]),
			Depth:   0,
		}},
	}
	seenNode := map[string]bool{rootNodeID: true}

	tablePK := make(map[string]string, len(dbSchema.Tables))
	for _, t := range dbSchema.Tables {
		for _, c := range t.Columns {
			if c.IsPK {
				tablePK[t.ID] = c.Name
				break
			}
		}
	}

	rootRow := rootPage.Rows[0]

	// 1. Outgoing FKs (parent records referenced by this row)
	for _, rel := range dbSchema.Relations {
		if rel.FromTable != tableID {
			continue
		}
		fkVal, ok := rootRow[rel.FromCol]
		if !ok || fkVal == nil {
			continue
		}
		pPage, err := b.FollowFK(ctx, rel.ToTable, rel.ToCol, fkVal, maskPII)
		if err != nil || len(pPage.Rows) == 0 {
			continue
		}
		targetPK := tablePK[rel.ToTable]
		if targetPK == "" {
			targetPK = rel.ToCol
		}
		for i, r := range pPage.Rows {
			if i >= 5 {
				break
			}
			v := r[targetPK]
			nid := fmt.Sprintf("%s#%v", rel.ToTable, v)
			if !seenNode[nid] {
				seenNode[nid] = true
				graph.Nodes = append(graph.Nodes, schema.LineageNode{
					ID:      nid,
					TableID: rel.ToTable,
					PKCol:   targetPK,
					PKVal:   v,
					Preview: compactPreview(r),
					Depth:   -1,
				})
			}
			graph.Edges = append(graph.Edges, schema.LineageEdge{
				FromID:  rootNodeID,
				ToID:    nid,
				FromCol: rel.FromCol,
				ToCol:   rel.ToCol,
			})
		}
	}

	// 2. Incoming FKs (child records pointing to this row, capped at 8 per relation)
	for _, rel := range dbSchema.Relations {
		if rel.ToTable != tableID {
			continue
		}
		refVal, ok := rootRow[rel.ToCol]
		if !ok || refVal == nil {
			continue
		}
		cPage, err := b.FollowFK(ctx, rel.FromTable, rel.FromCol, refVal, maskPII)
		if err != nil || len(cPage.Rows) == 0 {
			continue
		}
		childPK := tablePK[rel.FromTable]
		for i, r := range cPage.Rows {
			if i >= 8 {
				break
			}
			var v any = i + 1
			if childPK != "" && r[childPK] != nil {
				v = r[childPK]
			}
			nid := fmt.Sprintf("%s#%v", rel.FromTable, v)
			if !seenNode[nid] {
				seenNode[nid] = true
				graph.Nodes = append(graph.Nodes, schema.LineageNode{
					ID:      nid,
					TableID: rel.FromTable,
					PKCol:   childPK,
					PKVal:   v,
					Preview: compactPreview(r),
					Depth:   1,
				})
			}
			graph.Edges = append(graph.Edges, schema.LineageEdge{
				FromID:  nid,
				ToID:    rootNodeID,
				FromCol: rel.FromCol,
				ToCol:   rel.ToCol,
			})
		}
	}
	return graph, nil
}

func compactPreview(row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	count := 0
	for k, v := range row {
		if count >= 6 {
			break
		}
		out[k] = v
		count++
	}
	return out
}

func (b *sqlBase) execReadOnlyRows(ctx context.Context, query string, args ...any) ([]string, []map[string]any, error) {
	tx, err := b.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		// Some drivers (e.g. certain SQL Server/Oracle configs) reject BeginTx ReadOnly; fall back to direct query.
		return scanRows(b.db.QueryContext(ctx, query, args...))
	}
	defer tx.Rollback()
	return scanRows(tx.QueryContext(ctx, query, args...))
}

func scanRows(rows *sql.Rows, err error) ([]string, []map[string]any, error) {
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				m[c] = string(b)
			} else {
				m[c] = vals[i]
			}
		}
		out = append(out, m)
	}
	return cols, out, rows.Err()
}

func splitTableID(id string) (string, string) {
	if dot := strings.IndexByte(id, '.'); dot >= 0 {
		return id[:dot], id[dot+1:]
	}
	return "", id
}

func isSafeIdent(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '$' || r == '-') {
			return false
		}
	}
	return true
}

func quoteDouble(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func quoteBacktick(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func quoteBracket(s string) string {
	return "[" + strings.ReplaceAll(s, "]", "]]") + "]"
}
