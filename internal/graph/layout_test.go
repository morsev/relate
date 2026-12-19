package graph

import (
	"fmt"
	"testing"

	"relate/internal/schema"
)

func buildLargeSingleSchema(n int) schema.DatabaseSchema {
	prefixes := []string{"user", "order", "billing", "catalog", "analytics", "inventory"}
	db := schema.DatabaseSchema{
		Engine: "postgres",
		Name:   "big_prod",
		Tables: make([]schema.Table, 0, n),
	}
	for i := 0; i < n; i++ {
		var name string
		if i < n-6 {
			p := prefixes[i%len(prefixes)]
			name = fmt.Sprintf("%s_tbl_%02d", p, i)
		} else {
			// Standalone unlinked tables
			name = fmt.Sprintf("misc_log_%02d", i)
		}
		id := "public." + name
		db.Tables = append(db.Tables, schema.Table{
			ID:     id,
			Schema: "public",
			Name:   name,
			Columns: []schema.Column{
				{Name: "id", Type: "bigint", IsPK: true},
				{Name: "parent_id", Type: "bigint", IsFK: i > 0 && i < n-6},
				{Name: "status", Type: "text"},
				{Name: "created_at", Type: "timestamp"},
			},
		})
		if i > 0 && i < n-6 {
			parentIdx := i % len(prefixes)
			if parentIdx != i {
				db.Relations = append(db.Relations, schema.Relation{
					ID:        fmt.Sprintf("fk_%d", i),
					FromTable: id,
					FromCol:   "parent_id",
					ToTable:   db.Tables[parentIdx].ID,
					ToCol:     "id",
				})
			}
		}
	}
	return db
}

func TestAllFiveLayoutsWith60SingleSchemaTables(t *testing.T) {
	db := buildLargeSingleSchema(60)
	modes := []LayoutMode{LayoutDomain, LayoutFlow, LayoutRadial, LayoutGrid, LayoutSchema}

	for _, mode := range modes {
		rects, clusters := ComputeLayoutMode(db, mode, nil)
		if len(rects) != 60 {
			t.Fatalf("mode %s: expected 60 rects, got %d", mode, len(rects))
		}
		// Verify zero overlapping cards
		ids := make([]string, 0, len(rects))
		for id := range rects {
			ids = append(ids, id)
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				a, b := rects[ids[i]], rects[ids[j]]
				if a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y {
					t.Fatalf("mode %s: cards %s (%+v) and %s (%+v) overlap", mode, ids[i], a, ids[j], b)
				}
			}
		}
		// Domain mode must split 60 single-schema tables into multiple domain islands instead of one giant public box!
		if mode == LayoutDomain && len(clusters) < 4 {
			t.Fatalf("mode domain: expected >=4 domain clusters for 60 tables, got %d (%+v)", len(clusters), clusters)
		}
	}
}
