package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"

	_ "github.com/microsoft/go-mssqldb"

	"relate/internal/schema"
)

type mssqlDriver struct {
	sqlBase
	dbName string
}

func (d *mssqlDriver) Engine() string { return "mssql" }

func (d *mssqlDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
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
		q := u.Query()
		if q.Get("database") != "" {
			d.dbName = q.Get("database")
		}
		if q.Get("ApplicationIntent") == "" {
			q.Set("ApplicationIntent", "ReadOnly")
		}
		u.RawQuery = q.Encode()
		effectiveDSN = u.String()
	}
	if d.dbName == "" {
		d.dbName = "sqlserver"
	}

	conn, err := sql.Open("sqlserver", effectiveDSN)
	if err != nil {
		_ = d.Close()
		return fmt.Errorf("open mssql: %w", err)
	}
	conn.SetMaxOpenConns(4)
	d.db = conn
	d.timeout = opts.Timeout
	d.dialect = dialectHooks{
		quoteIdent:  quoteBracket,
		placeholder: func(i int) string { return fmt.Sprintf("@p%d", i) },
		limitSQL: func(q string, limit int) string {
			if strings.HasPrefix(strings.ToUpper(q), "SELECT ") {
				return fmt.Sprintf("SELECT TOP (%d) %s", limit, q[7:])
			}
			return q
		},
		useSchema: true,
	}

	pctx, cancel := d.queryCtx(ctx)
	defer cancel()
	if err := conn.PingContext(pctx); err != nil {
		_ = d.Close()
		return fmt.Errorf("ping mssql: %w", err)
	}
	return nil
}

func (d *mssqlDriver) Introspect(ctx context.Context, filterSchemas []string) (schema.DatabaseSchema, error) {
	qctx, cancel := d.queryCtx(ctx)
	defer cancel()

	allowed := make(map[string]bool, len(filterSchemas))
	for _, s := range filterSchemas {
		allowed[s] = true
	}

	// 1. Tables + catalog row counts via sys.dm_db_partition_stats
	tblRows, err := d.db.QueryContext(qctx, `
		SELECT s.name, t.name, COALESCE(SUM(p.row_count), 0), COALESCE(SUM(p.used_page_count) * 8192, 0)
		FROM sys.tables t
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		LEFT JOIN sys.dm_db_partition_stats p ON p.object_id = t.object_id AND p.index_id IN (0, 1)
		WHERE t.is_ms_shipped = 0
		GROUP BY s.name, t.name
		ORDER BY s.name, t.name`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("mssql tables: %w", err)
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
		SELECT s.name, t.name, c.name, ty.name, c.is_nullable
		FROM sys.columns c
		JOIN sys.tables t ON t.object_id = c.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.types ty ON ty.user_type_id = c.user_type_id
		WHERE t.is_ms_shipped = 0
		ORDER BY s.name, t.name, c.column_id`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("mssql columns: %w", err)
	}
	defer colRows.Close()
	for colRows.Next() {
		var sc, tbl, col, dtype string
		var nullable bool
		if err := colRows.Scan(&sc, &tbl, &col, &dtype, &nullable); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if t, ok := tablesMap[schema.TableID(sc, tbl)]; ok {
			t.Columns = append(t.Columns, schema.Column{
				Name:     col,
				Type:     dtype,
				Nullable: nullable,
			})
		}
	}

	// 3. Indexes + PKs
	idxRows, err := d.db.QueryContext(qctx, `
		SELECT s.name, t.name, i.name, i.is_unique, i.is_primary_key, c.name
		FROM sys.indexes i
		JOIN sys.tables t ON t.object_id = i.object_id
		JOIN sys.schemas s ON s.schema_id = t.schema_id
		JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
		JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
		WHERE t.is_ms_shipped = 0 AND i.name IS NOT NULL
		ORDER BY s.name, t.name, i.name, ic.key_ordinal`)
	if err == nil {
		defer idxRows.Close()
		idxMap := make(map[string]*schema.Index)
		for idxRows.Next() {
			var sc, tbl, idxName, col string
			var isUniq, isPK bool
			if err := idxRows.Scan(&sc, &tbl, &idxName, &isUniq, &isPK, &col); err != nil {
				continue
			}
			tid := schema.TableID(sc, tbl)
			t, ok := tablesMap[tid]
			if !ok {
				continue
			}
			if isPK || isUniq {
				for ci := range t.Columns {
					if t.Columns[ci].Name == col {
						if isPK {
							t.Columns[ci].IsPK = true
						}
						if isUniq {
							t.Columns[ci].IsUnique = true
						}
					}
				}
			}
			key := tid + "::" + idxName
			idx, exists := idxMap[key]
			if !exists {
				t.Indexes = append(t.Indexes, schema.Index{
					Name:     idxName,
					IsUnique: isUniq,
					IsPK:     isPK,
					Scans:    -1,
				})
				idx = &t.Indexes[len(t.Indexes)-1]
				idxMap[key] = idx
			}
			idx.Columns = append(idx.Columns, col)
		}
	}

	// 4. Foreign Keys
	var relations []schema.Relation
	fkRows, err := d.db.QueryContext(qctx, `
		SELECT fk.name,
		       s1.name, t1.name, c1.name,
		       s2.name, t2.name, c2.name
		FROM sys.foreign_keys fk
		JOIN sys.foreign_key_columns fkc ON fkc.constraint_object_id = fk.object_id
		JOIN sys.tables t1 ON t1.object_id = fkc.parent_object_id
		JOIN sys.schemas s1 ON s1.schema_id = t1.schema_id
		JOIN sys.columns c1 ON c1.object_id = t1.object_id AND c1.column_id = fkc.parent_column_id
		JOIN sys.tables t2 ON t2.object_id = fkc.referenced_object_id
		JOIN sys.schemas s2 ON s2.schema_id = t2.schema_id
		JOIN sys.columns c2 ON c2.object_id = t2.object_id AND c2.column_id = fkc.referenced_column_id`)
	if err == nil {
		defer fkRows.Close()
		for fkRows.Next() {
			var fkName, fSc, fTbl, fCol, tSc, tTbl, tCol string
			if err := fkRows.Scan(&fkName, &fSc, &fTbl, &fCol, &tSc, &tTbl, &tCol); err != nil {
				continue
			}
			fID := schema.TableID(fSc, fTbl)
			tID := schema.TableID(tSc, tTbl)
			if _, ok := tablesMap[fID]; !ok {
				continue
			}
			card := "1:N"
			for ci := range tablesMap[fID].Columns {
				if tablesMap[fID].Columns[ci].Name == fCol {
					tablesMap[fID].Columns[ci].IsFK = true
					if tablesMap[fID].Columns[ci].IsPK || tablesMap[fID].Columns[ci].IsUnique {
						card = "1:1"
					}
				}
			}
			relations = append(relations, schema.Relation{
				ID:          fkName,
				FromTable:   fID,
				FromCol:     fCol,
				ToTable:     tID,
				ToCol:       tCol,
				Cardinality: card,
			})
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
		Engine:    "mssql",
		Name:      d.dbName,
		Schemas:   schemas,
		Tables:    outTables,
		Relations: relations,
	}, nil
}
