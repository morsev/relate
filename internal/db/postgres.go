package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib"

	"relate/internal/schema"
)

type postgresDriver struct {
	sqlBase
	dbName string
}

func (d *postgresDriver) Engine() string { return "postgres" }

func (d *postgresDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
	effectiveDSN := dsn
	if opts.SSH != nil && opts.SSH.Host != "" {
		tun, err := OpenSSHTunnel(*opts.SSH)
		if err != nil {
			return err
		}
		d.tunnel = tun
		effectiveDSN = rewriteDSNHost(effectiveDSN, tun.LocalAddr())
	}

	if u, err := url.Parse(effectiveDSN); err == nil {
		d.dbName = strings.TrimPrefix(u.Path, "/")
		q := u.Query()
		if q.Get("default_transaction_read_only") == "" {
			q.Set("default_transaction_read_only", "on")
		}
		u.RawQuery = q.Encode()
		effectiveDSN = u.String()
	}
	if d.dbName == "" {
		d.dbName = "postgres"
	}

	conn, err := sql.Open("pgx", effectiveDSN)
	if err != nil {
		_ = d.Close()
		return fmt.Errorf("open postgres: %w", err)
	}
	conn.SetMaxOpenConns(4)
	d.db = conn
	d.timeout = opts.Timeout
	d.dialect = dialectHooks{
		quoteIdent:  quoteDouble,
		placeholder: func(i int) string { return fmt.Sprintf("$%d", i) },
		limitSQL:    func(q string, limit int) string { return fmt.Sprintf("%s LIMIT %d", q, limit) },
		useSchema:   true,
	}

	pctx, cancel := d.queryCtx(ctx)
	defer cancel()
	if err := conn.PingContext(pctx); err != nil {
		_ = d.Close()
		return fmt.Errorf("ping postgres: %w", err)
	}
	return nil
}

func (d *postgresDriver) Introspect(ctx context.Context, filterSchemas []string) (schema.DatabaseSchema, error) {
	qctx, cancel := d.queryCtx(ctx)
	defer cancel()

	// 1. Tables + catalog row estimates (zero COUNT(*)) + total relation size
	tblRows, err := d.db.QueryContext(qctx, `
		SELECT n.nspname, c.relname, GREATEST(c.reltuples::bigint, 0), pg_total_relation_size(c.oid)
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
		ORDER BY n.nspname, c.relname`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("postgres tables: %w", err)
	}
	defer tblRows.Close()

	allowed := make(map[string]bool, len(filterSchemas))
	for _, s := range filterSchemas {
		allowed[s] = true
	}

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
		SELECT table_schema, table_name, column_name, data_type, is_nullable, COALESCE(column_default, '')
		FROM information_schema.columns
		WHERE table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY table_schema, table_name, ordinal_position`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("postgres columns: %w", err)
	}
	defer colRows.Close()
	for colRows.Next() {
		var sc, tbl, col, dtype, nullable, dflt string
		if err := colRows.Scan(&sc, &tbl, &col, &dtype, &nullable, &dflt); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if t, ok := tablesMap[schema.TableID(sc, tbl)]; ok {
			t.Columns = append(t.Columns, schema.Column{
				Name:     col,
				Type:     dtype,
				Nullable: nullable == "YES",
				Default:  dflt,
			})
		}
	}

	// 3. Primary Keys & Unique Constraints
	pkRows, err := d.db.QueryContext(qctx, `
		SELECT n.nspname, c.relname, a.attname, con.contype
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = ANY(con.conkey)
		WHERE con.contype IN ('p', 'u')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')`)
	if err == nil {
		defer pkRows.Close()
		for pkRows.Next() {
			var sc, tbl, col, contype string
			if err := pkRows.Scan(&sc, &tbl, &col, &contype); err == nil {
				if t, ok := tablesMap[schema.TableID(sc, tbl)]; ok {
					for i := range t.Columns {
						if t.Columns[i].Name == col {
							if contype == "p" {
								t.Columns[i].IsPK = true
							} else if contype == "u" {
								t.Columns[i].IsUnique = true
							}
						}
					}
				}
			}
		}
	}

	// 4. Foreign Keys
	var relations []schema.Relation
	fkRows, err := d.db.QueryContext(qctx, `
		SELECT con.conname,
		       ns1.nspname, c1.relname, a1.attname,
		       ns2.nspname, c2.relname, a2.attname
		FROM pg_constraint con
		JOIN pg_class c1 ON c1.oid = con.conrelid
		JOIN pg_namespace ns1 ON ns1.oid = c1.relnamespace
		JOIN pg_class c2 ON c2.oid = con.confrelid
		JOIN pg_namespace ns2 ON ns2.oid = c2.relnamespace
		JOIN pg_attribute a1 ON a1.attrelid = c1.oid AND a1.attnum = con.conkey[1]
		JOIN pg_attribute a2 ON a2.attrelid = c2.oid AND a2.attnum = con.confkey[1]
		WHERE con.contype = 'f'
		  AND ns1.nspname NOT IN ('pg_catalog', 'information_schema')`)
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
			if t := tablesMap[fID]; t != nil {
				for i := range t.Columns {
					if t.Columns[i].Name == fCol {
						t.Columns[i].IsFK = true
						if t.Columns[i].IsPK || t.Columns[i].IsUnique {
							card = "1:1"
						}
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

	// 5. Indexes + usage stats (pg_stat_user_indexes.idx_scan)
	idxRows, err := d.db.QueryContext(qctx, `
		SELECT ns.nspname, t.relname, i.relname, ix.indisunique, ix.indisprimary,
		       COALESCE(s.idx_scan, -1),
		       array_to_string(ARRAY(
		         SELECT a.attname FROM unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord)
		         JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		         ORDER BY k.ord
		       ), ',')
		FROM pg_index ix
		JOIN pg_class t ON t.oid = ix.indrelid
		JOIN pg_class i ON i.oid = ix.indexrelid
		JOIN pg_namespace ns ON ns.oid = t.relnamespace
		LEFT JOIN pg_stat_user_indexes s ON s.indexrelid = i.oid
		WHERE ns.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')`)
	if err == nil {
		defer idxRows.Close()
		for idxRows.Next() {
			var sc, tbl, idxName, colsCSV string
			var isUniq, isPK bool
			var scans int64
			if err := idxRows.Scan(&sc, &tbl, &idxName, &isUniq, &isPK, &scans, &colsCSV); err == nil {
				if t, ok := tablesMap[schema.TableID(sc, tbl)]; ok && colsCSV != "" {
					t.Indexes = append(t.Indexes, schema.Index{
						Name:     idxName,
						Columns:  strings.Split(colsCSV, ","),
						IsUnique: isUniq,
						IsPK:     isPK,
						Scans:    scans,
					})
				}
			}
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
		Engine:    "postgres",
		Name:      d.dbName,
		Schemas:   schemas,
		Tables:    outTables,
		Relations: relations,
	}, nil
}
