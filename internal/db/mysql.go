package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"

	_ "github.com/go-sql-driver/mysql"

	"relate/internal/schema"
)

type mysqlDriver struct {
	sqlBase
	dbName string
}

func (d *mysqlDriver) Engine() string { return "mysql" }

func (d *mysqlDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
	effectiveDSN := normalizeMySQLDSN(dsn)
	if opts.SSH != nil && opts.SSH.Host != "" {
		tun, err := OpenSSHTunnel(*opts.SSH)
		if err != nil {
			return err
		}
		d.tunnel = tun
		effectiveDSN = rewriteDSNHost(effectiveDSN, tun.LocalAddr())
	}

	if idx := strings.LastIndexByte(effectiveDSN, '/'); idx >= 0 {
		rest := effectiveDSN[idx+1:]
		if q := strings.IndexByte(rest, '?'); q >= 0 {
			rest = rest[:q]
		}
		d.dbName = rest
	}
	if d.dbName == "" {
		d.dbName = "mysql"
	}

	conn, err := sql.Open("mysql", effectiveDSN)
	if err != nil {
		_ = d.Close()
		return fmt.Errorf("open mysql: %w", err)
	}
	conn.SetMaxOpenConns(4)
	d.db = conn
	d.timeout = opts.Timeout
	d.dialect = dialectHooks{
		quoteIdent:  quoteBacktick,
		placeholder: func(int) string { return "?" },
		limitSQL:    func(q string, limit int) string { return fmt.Sprintf("%s LIMIT %d", q, limit) },
		useSchema:   true,
	}

	pctx, cancel := d.queryCtx(ctx)
	defer cancel()
	if err := conn.PingContext(pctx); err != nil {
		_ = d.Close()
		return fmt.Errorf("ping mysql: %w", err)
	}
	return nil
}

// normalizeMySQLDSN converts mysql://user:pass@host:port/db URLs into go-sql-driver/mysql format.
func normalizeMySQLDSN(dsn string) string {
	trimmed := strings.TrimSpace(dsn)
	if !strings.HasPrefix(strings.ToLower(trimmed), "mysql://") {
		return trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	userPass := ""
	if u.User != nil {
		userPass = u.User.String() + "@"
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":3306"
	}
	db := strings.TrimPrefix(u.Path, "/")
	out := fmt.Sprintf("%stcp(%s)/%s", userPass, host, db)
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

func (d *mysqlDriver) Introspect(ctx context.Context, filterSchemas []string) (schema.DatabaseSchema, error) {
	qctx, cancel := d.queryCtx(ctx)
	defer cancel()

	allowed := make(map[string]bool, len(filterSchemas))
	for _, s := range filterSchemas {
		allowed[s] = true
	}

	// 1. Tables + catalog row estimates (zero COUNT(*))
	tblRows, err := d.db.QueryContext(qctx, `
		SELECT TABLE_SCHEMA, TABLE_NAME, COALESCE(TABLE_ROWS, 0), COALESCE(DATA_LENGTH + INDEX_LENGTH, 0)
		FROM information_schema.TABLES
		WHERE TABLE_TYPE = 'BASE TABLE'
		  AND TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
		ORDER BY TABLE_SCHEMA, TABLE_NAME`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("mysql tables: %w", err)
	}
	defer tblRows.Close()

	tablesMap := make(map[string]*schema.Table)
	var tableOrder []string
	schemaSet := make(map[string]bool)
	for tblRows.Next() {
		var sc, name string
		var est, sz int64
		if err := tblRows.Scan(&sc, &name, &est, &sz); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if len(allowed) > 0 && !allowed[sc] {
			continue
		}
		id := schema.TableID(sc, name)
		tablesMap[id] = &schema.Table{
			ID:          id,
			Schema:      sc,
			Name:        name,
			RowEstimate: est,
			SizeBytes:   sz,
		}
		tableOrder = append(tableOrder, id)
		schemaSet[sc] = true
	}

	// 2. Columns
	colRows, err := d.db.QueryContext(qctx, `
		SELECT TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY, COALESCE(COLUMN_DEFAULT, '')
		FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
		ORDER BY TABLE_SCHEMA, TABLE_NAME, ORDINAL_POSITION`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("mysql columns: %w", err)
	}
	defer colRows.Close()
	for colRows.Next() {
		var sc, tbl, col, ctype, nullable, key, dflt string
		if err := colRows.Scan(&sc, &tbl, &col, &ctype, &nullable, &key, &dflt); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if t, ok := tablesMap[schema.TableID(sc, tbl)]; ok {
			t.Columns = append(t.Columns, schema.Column{
				Name:     col,
				Type:     ctype,
				Nullable: nullable == "YES",
				IsPK:     key == "PRI",
				IsUnique: key == "UNI",
				Default:  dflt,
			})
		}
	}

	// 3. Foreign Keys
	var relations []schema.Relation
	fkRows, err := d.db.QueryContext(qctx, `
		SELECT CONSTRAINT_NAME, TABLE_SCHEMA, TABLE_NAME, COLUMN_NAME,
		       REFERENCED_TABLE_SCHEMA, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME
		FROM information_schema.KEY_COLUMN_USAGE
		WHERE REFERENCED_TABLE_NAME IS NOT NULL
		  AND TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')`)
	if err == nil {
		defer fkRows.Close()
		for fkRows.Next() {
			var conName, fSc, fTbl, fCol, tSc, tTbl, tCol string
			if err := fkRows.Scan(&conName, &fSc, &fTbl, &fCol, &tSc, &tTbl, &tCol); err != nil {
				continue
			}
			fID := schema.TableID(fSc, fTbl)
			tID := schema.TableID(tSc, tTbl)
			if _, ok := tablesMap[fID]; !ok {
				continue
			}
			card := "1:N"
			for i := range tablesMap[fID].Columns {
				if tablesMap[fID].Columns[i].Name == fCol {
					tablesMap[fID].Columns[i].IsFK = true
					if tablesMap[fID].Columns[i].IsPK || tablesMap[fID].Columns[i].IsUnique {
						card = "1:1"
					}
				}
			}
			relations = append(relations, schema.Relation{
				ID:          conName,
				FromTable:   fID,
				FromCol:     fCol,
				ToTable:     tID,
				ToCol:       tCol,
				Cardinality: card,
			})
		}
	}

	// 4. Indexes
	idxRows, err := d.db.QueryContext(qctx, `
		SELECT TABLE_SCHEMA, TABLE_NAME, INDEX_NAME, NON_UNIQUE, COLUMN_NAME
		FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
		ORDER BY TABLE_SCHEMA, TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX`)
	if err == nil {
		defer idxRows.Close()
		idxMap := make(map[string]*schema.Index)
		for idxRows.Next() {
			var sc, tbl, idxName, col string
			var nonUnique int
			if err := idxRows.Scan(&sc, &tbl, &idxName, &nonUnique, &col); err != nil {
				continue
			}
			tid := schema.TableID(sc, tbl)
			t, ok := tablesMap[tid]
			if !ok {
				continue
			}
			key := tid + "::" + idxName
			idx, exists := idxMap[key]
			if !exists {
				t.Indexes = append(t.Indexes, schema.Index{
					Name:     idxName,
					IsUnique: nonUnique == 0,
					IsPK:     idxName == "PRIMARY",
					Scans:    -1,
				})
				idx = &t.Indexes[len(t.Indexes)-1]
				idxMap[key] = idx
			}
			idx.Columns = append(idx.Columns, col)
		}
	}

	outTables := make([]schema.Table, 0, len(tableOrder))
	for _, id := range tableOrder {
		outTables = append(outTables, *tablesMap[id])
	}
	schemas := make([]string, 0, len(schemaSet))
	for sc := range schemaSet {
		schemas = append(schemas, sc)
	}
	sort.Strings(schemas)

	return schema.DatabaseSchema{
		Engine:    "mysql",
		Name:      d.dbName,
		Schemas:   schemas,
		Tables:    outTables,
		Relations: relations,
	}, nil
}
