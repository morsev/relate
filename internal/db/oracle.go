package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"sort"
	"strings"

	_ "github.com/sijms/go-ora/v2"

	"relate/internal/schema"
)

type oracleDriver struct {
	sqlBase
	dbName string
}

func (d *oracleDriver) Engine() string { return "oracle" }

func (d *oracleDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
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
	}
	if d.dbName == "" {
		d.dbName = "oracle"
	}

	conn, err := sql.Open("oracle", effectiveDSN)
	if err != nil {
		_ = d.Close()
		return fmt.Errorf("open oracle: %w", err)
	}
	conn.SetMaxOpenConns(4)
	d.db = conn
	d.timeout = opts.Timeout
	d.dialect = dialectHooks{
		quoteIdent:  quoteDouble,
		placeholder: func(i int) string { return fmt.Sprintf(":%d", i) },
		limitSQL:    func(q string, limit int) string { return fmt.Sprintf("%s FETCH FIRST %d ROWS ONLY", q, limit) },
		useSchema:   true,
	}

	pctx, cancel := d.queryCtx(ctx)
	defer cancel()
	if err := conn.PingContext(pctx); err != nil {
		_ = d.Close()
		return fmt.Errorf("ping oracle: %w", err)
	}
	return nil
}

func (d *oracleDriver) Introspect(ctx context.Context, filterSchemas []string) (schema.DatabaseSchema, error) {
	qctx, cancel := d.queryCtx(ctx)
	defer cancel()

	allowed := make(map[string]bool, len(filterSchemas))
	for _, s := range filterSchemas {
		allowed[strings.ToUpper(s)] = true
	}

	// 1. Tables + NUM_ROWS estimate (zero COUNT(*))
	tblRows, err := d.db.QueryContext(qctx, `
		SELECT OWNER, TABLE_NAME, NVL(NUM_ROWS, 0)
		FROM ALL_TABLES
		WHERE OWNER NOT IN ('SYS','SYSTEM','XDB','CTXSYS','MDSYS','ORDSYS','WMSYS','EXFSYS','DBSNMP','OUTLN','APEX_PUBLIC_USER')
		ORDER BY OWNER, TABLE_NAME`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("oracle tables: %w", err)
	}
	defer tblRows.Close()

	tablesMap := make(map[string]*schema.Table)
	var tableOrder []string
	schemaSet := make(map[string]bool)
	for tblRows.Next() {
		var owner, name string
		var est int64
		if err := tblRows.Scan(&owner, &name, &est); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if len(allowed) > 0 && !allowed[strings.ToUpper(owner)] {
			continue
		}
		id := schema.TableID(owner, name)
		tablesMap[id] = &schema.Table{
			ID:          id,
			Schema:      owner,
			Name:        name,
			RowEstimate: est,
		}
		tableOrder = append(tableOrder, id)
		schemaSet[owner] = true
	}

	// 2. Columns
	colRows, err := d.db.QueryContext(qctx, `
		SELECT OWNER, TABLE_NAME, COLUMN_NAME, DATA_TYPE, NULLABLE
		FROM ALL_TAB_COLUMNS
		WHERE OWNER NOT IN ('SYS','SYSTEM','XDB','CTXSYS','MDSYS','ORDSYS','WMSYS','EXFSYS','DBSNMP','OUTLN','APEX_PUBLIC_USER')
		ORDER BY OWNER, TABLE_NAME, COLUMN_ID`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("oracle columns: %w", err)
	}
	defer colRows.Close()
	for colRows.Next() {
		var owner, tbl, col, dtype, nullable string
		if err := colRows.Scan(&owner, &tbl, &col, &dtype, &nullable); err != nil {
			return schema.DatabaseSchema{}, err
		}
		if t, ok := tablesMap[schema.TableID(owner, tbl)]; ok {
			t.Columns = append(t.Columns, schema.Column{
				Name:     col,
				Type:     strings.ToLower(dtype),
				Nullable: nullable == "Y",
			})
		}
	}

	// 3. PKs & Unique constraints
	pkRows, err := d.db.QueryContext(qctx, `
		SELECT c.OWNER, c.TABLE_NAME, cc.COLUMN_NAME, c.CONSTRAINT_TYPE
		FROM ALL_CONSTRAINTS c
		JOIN ALL_CONS_COLUMNS cc ON c.OWNER = cc.OWNER AND c.CONSTRAINT_NAME = cc.CONSTRAINT_NAME
		WHERE c.CONSTRAINT_TYPE IN ('P', 'U')
		  AND c.OWNER NOT IN ('SYS','SYSTEM','XDB','CTXSYS','MDSYS','ORDSYS','WMSYS','EXFSYS','DBSNMP','OUTLN','APEX_PUBLIC_USER')`)
	if err == nil {
		defer pkRows.Close()
		for pkRows.Next() {
			var owner, tbl, col, ctype string
			if err := pkRows.Scan(&owner, &tbl, &col, &ctype); err == nil {
				if t, ok := tablesMap[schema.TableID(owner, tbl)]; ok {
					for ci := range t.Columns {
						if t.Columns[ci].Name == col {
							if ctype == "P" {
								t.Columns[ci].IsPK = true
							} else if ctype == "U" {
								t.Columns[ci].IsUnique = true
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
		SELECT a.CONSTRAINT_NAME,
		       a.OWNER, a.TABLE_NAME, a.COLUMN_NAME,
		       b.OWNER, b.TABLE_NAME, b.COLUMN_NAME
		FROM ALL_CONSTRAINTS c
		JOIN ALL_CONS_COLUMNS a ON c.OWNER = a.OWNER AND c.CONSTRAINT_NAME = a.CONSTRAINT_NAME AND a.POSITION = 1
		JOIN ALL_CONS_COLUMNS b ON c.R_OWNER = b.OWNER AND c.R_CONSTRAINT_NAME = b.CONSTRAINT_NAME AND b.POSITION = 1
		WHERE c.CONSTRAINT_TYPE = 'R'
		  AND c.OWNER NOT IN ('SYS','SYSTEM','XDB','CTXSYS','MDSYS','ORDSYS','WMSYS','EXFSYS','DBSNMP','OUTLN','APEX_PUBLIC_USER')`)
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
			for ci := range tablesMap[fID].Columns {
				if tablesMap[fID].Columns[ci].Name == fCol {
					tablesMap[fID].Columns[ci].IsFK = true
					if tablesMap[fID].Columns[ci].IsPK || tablesMap[fID].Columns[ci].IsUnique {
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

	// 5. Indexes
	idxRows, err := d.db.QueryContext(qctx, `
		SELECT i.TABLE_OWNER, i.TABLE_NAME, i.INDEX_NAME, i.UNIQUENESS, ic.COLUMN_NAME
		FROM ALL_INDEXES i
		JOIN ALL_IND_COLUMNS ic ON i.OWNER = ic.INDEX_OWNER AND i.INDEX_NAME = ic.INDEX_NAME
		WHERE i.TABLE_OWNER NOT IN ('SYS','SYSTEM','XDB','CTXSYS','MDSYS','ORDSYS','WMSYS','EXFSYS','DBSNMP','OUTLN','APEX_PUBLIC_USER')
		ORDER BY i.TABLE_OWNER, i.TABLE_NAME, i.INDEX_NAME, ic.COLUMN_POSITION`)
	if err == nil {
		defer idxRows.Close()
		idxMap := make(map[string]*schema.Index)
		for idxRows.Next() {
			var owner, tbl, idxName, uniq, col string
			if err := idxRows.Scan(&owner, &tbl, &idxName, &uniq, &col); err != nil {
				continue
			}
			tid := schema.TableID(owner, tbl)
			t, ok := tablesMap[tid]
			if !ok {
				continue
			}
			key := tid + "::" + idxName
			idx, exists := idxMap[key]
			if !exists {
				t.Indexes = append(t.Indexes, schema.Index{
					Name:     idxName,
					IsUnique: uniq == "UNIQUE",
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
		Engine:    "oracle",
		Name:      d.dbName,
		Schemas:   schemas,
		Tables:    outTables,
		Relations: relations,
	}, nil
}
