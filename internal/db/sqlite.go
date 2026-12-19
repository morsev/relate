package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"relate/internal/schema"
)

type sqliteDriver struct {
	sqlBase
	dbName string
}

func (d *sqliteDriver) Engine() string { return "sqlite" }

func (d *sqliteDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
	clean := strings.TrimSpace(dsn)
	clean = strings.TrimPrefix(clean, "sqlite://")
	d.dbName = filepath.Base(clean)
	if d.dbName == "" || d.dbName == "." {
		d.dbName = "sqlite"
	}

	// Enforce read-only mode on file databases; allow :memory: with query_only pragma.
	openDSN := clean
	if clean != ":memory:" && !strings.Contains(clean, "mode=") {
		if strings.HasPrefix(clean, "file:") {
			if strings.Contains(clean, "?") {
				openDSN = clean + "&mode=ro"
			} else {
				openDSN = clean + "?mode=ro"
			}
		} else {
			openDSN = "file:" + filepath.ToSlash(clean) + "?mode=ro"
		}
	}

	conn, err := sql.Open("sqlite", openDSN)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return fmt.Errorf("ping sqlite: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
		_ = conn.Close()
		return fmt.Errorf("sqlite query_only: %w", err)
	}

	d.db = conn
	d.timeout = opts.Timeout
	d.dialect = dialectHooks{
		quoteIdent:  quoteDouble,
		placeholder: func(int) string { return "?" },
		limitSQL:    func(q string, limit int) string { return fmt.Sprintf("%s LIMIT %d", q, limit) },
		useSchema:   false,
	}
	return nil
}

func (d *sqliteDriver) Introspect(ctx context.Context, _ []string) (schema.DatabaseSchema, error) {
	qctx, cancel := d.queryCtx(ctx)
	defer cancel()

	rows, err := d.db.QueryContext(qctx, `SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return schema.DatabaseSchema{}, fmt.Errorf("sqlite tables: %w", err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return schema.DatabaseSchema{}, err
		}
		names = append(names, name)
	}
	rows.Close()

	out := schema.DatabaseSchema{
		Engine:  "sqlite",
		Name:    d.dbName,
		Schemas: []string{"main"},
	}

	for _, tblName := range names {
		t := schema.Table{
			ID:     schema.TableID("main", tblName),
			Schema: "main",
			Name:   tblName,
		}

		// Columns via PRAGMA table_info
		cRows, err := d.db.QueryContext(qctx, fmt.Sprintf("PRAGMA table_info(%s)", quoteDouble(tblName)))
		if err != nil {
			return schema.DatabaseSchema{}, err
		}
		for cRows.Next() {
			var cid, notnull, pk int
			var name, ctype string
			var dflt sql.NullString
			if err := cRows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				cRows.Close()
				return schema.DatabaseSchema{}, err
			}
			t.Columns = append(t.Columns, schema.Column{
				Name:     name,
				Type:     strings.ToLower(ctype),
				Nullable: notnull == 0 && pk == 0,
				IsPK:     pk > 0,
				Default:  dflt.String,
			})
		}
		cRows.Close()

		// Foreign keys via PRAGMA foreign_key_list
		fkRows, err := d.db.QueryContext(qctx, fmt.Sprintf("PRAGMA foreign_key_list(%s)", quoteDouble(tblName)))
		if err == nil {
			for fkRows.Next() {
				var id, seq int
				var refTbl, fromCol, toCol, onUpd, onDel, match string
				if err := fkRows.Scan(&id, &seq, &refTbl, &fromCol, &toCol, &onUpd, &onDel, &match); err != nil {
					break
				}
				if toCol == "" {
					toCol = "id"
				}
				card := "1:N"
				for ci := range t.Columns {
					if strings.EqualFold(t.Columns[ci].Name, fromCol) {
						t.Columns[ci].IsFK = true
						if t.Columns[ci].IsPK || t.Columns[ci].IsUnique {
							card = "1:1"
						}
					}
				}
				out.Relations = append(out.Relations, schema.Relation{
					ID:          fmt.Sprintf("fk_%s_%s_%s", tblName, fromCol, refTbl),
					FromTable:   t.ID,
					FromCol:     fromCol,
					ToTable:     schema.TableID("main", refTbl),
					ToCol:       toCol,
					Cardinality: card,
				})
			}
			fkRows.Close()
		}

		// Indexes via PRAGMA index_list + index_info
		iRows, err := d.db.QueryContext(qctx, fmt.Sprintf("PRAGMA index_list(%s)", quoteDouble(tblName)))
		if err == nil {
			type rawIdx struct {
				name   string
				unique bool
				origin string
			}
			var rIdxs []rawIdx
			for iRows.Next() {
				var seq, unique, partial int
				var name, origin string
				if err := iRows.Scan(&seq, &name, &unique, &origin, &partial); err == nil {
					rIdxs = append(rIdxs, rawIdx{name: name, unique: unique == 1, origin: origin})
				}
			}
			iRows.Close()

			for _, ri := range rIdxs {
				iiRows, err := d.db.QueryContext(qctx, fmt.Sprintf("PRAGMA index_info(%s)", quoteDouble(ri.name)))
				if err != nil {
					continue
				}
				var cols []string
				for iiRows.Next() {
					var seqno, cid int
					var cname sql.NullString
					if err := iiRows.Scan(&seqno, &cid, &cname); err == nil && cname.Valid {
						cols = append(cols, cname.String)
					}
				}
				iiRows.Close()
				if len(cols) == 1 && ri.unique {
					for ci := range t.Columns {
						if strings.EqualFold(t.Columns[ci].Name, cols[0]) {
							t.Columns[ci].IsUnique = true
						}
					}
				}
				t.Indexes = append(t.Indexes, schema.Index{
					Name:     ri.name,
					Columns:  cols,
					IsUnique: ri.unique,
					IsPK:     ri.origin == "pk",
					Scans:    -1,
				})
			}
		}

		out.Tables = append(out.Tables, t)
	}
	return out, nil
}
