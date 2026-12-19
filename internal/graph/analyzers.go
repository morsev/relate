package graph

import (
	"fmt"
	"sort"
	"strings"

	"relate/internal/schema"
)

// InferVirtualRelations scans columns matching *_id or *Id against existing tables
// and returns inferred virtual relations that are not already present as physical FKs.
func InferVirtualRelations(db schema.DatabaseSchema) []schema.Relation {
	existing := make(map[string]bool, len(db.Relations))
	for _, r := range db.Relations {
		existing[strings.ToLower(r.FromTable+"."+r.FromCol+"->"+r.ToTable)] = true
	}

	// Build lookup from singular/plural lowercase table names -> candidate tables.
	byName := make(map[string][]schema.Table, len(db.Tables)*2)
	for _, t := range db.Tables {
		low := strings.ToLower(t.Name)
		byName[low] = append(byName[low], t)
		if sing := singularize(low); sing != low {
			byName[sing] = append(byName[sing], t)
		}
	}

	var virtual []schema.Relation
	for _, t := range db.Tables {
		for _, col := range t.Columns {
			if col.IsFK {
				continue
			}
			stem := extractFKStem(col.Name)
			if stem == "" {
				continue
			}
			cands := byName[stem]
			if len(cands) == 0 {
				continue
			}
			// Prefer a candidate in the same schema, otherwise first match.
			target := cands[0]
			for _, c := range cands {
				if c.Schema == t.Schema {
					target = c
					break
				}
			}
			if target.ID == t.ID {
				continue
			}
			pkCol := primaryKeyCol(target)
			if pkCol == "" {
				continue
			}
			key := strings.ToLower(t.ID + "." + col.Name + "->" + target.ID)
			if existing[key] {
				continue
			}
			existing[key] = true
			card := "1:N"
			if col.IsPK || col.IsUnique {
				card = "1:1"
			}
			virtual = append(virtual, schema.Relation{
				ID:          fmt.Sprintf("vfk_%s_%s_%s", t.Name, col.Name, target.Name),
				FromTable:   t.ID,
				FromCol:     col.Name,
				ToTable:     target.ID,
				ToCol:       pkCol,
				Cardinality: card,
				Virtual:     true,
			})
		}
	}
	return virtual
}

func extractFKStem(colName string) string {
	low := strings.ToLower(colName)
	if strings.HasSuffix(low, "_id") && len(low) > 3 {
		return strings.TrimSuffix(low, "_id")
	}
	if strings.HasSuffix(colName, "Id") && len(colName) > 2 {
		return strings.ToLower(colName[:len(colName)-2])
	}
	return ""
}

func singularize(name string) string {
	if strings.HasSuffix(name, "ies") && len(name) > 4 {
		return name[:len(name)-3] + "y"
	}
	if strings.HasSuffix(name, "ses") && len(name) > 4 {
		return name[:len(name)-2]
	}
	if strings.HasSuffix(name, "s") && !strings.HasSuffix(name, "ss") && len(name) > 2 {
		return name[:len(name)-1]
	}
	return name
}

func primaryKeyCol(t schema.Table) string {
	for _, c := range t.Columns {
		if c.IsPK {
			return c.Name
		}
	}
	for _, c := range t.Columns {
		if strings.EqualFold(c.Name, "id") {
			return c.Name
		}
	}
	return ""
}

// AnalyzeHealth inspects catalog metadata with zero data queries to detect schema issues.
func AnalyzeHealth(db schema.DatabaseSchema) []schema.HealthFinding {
	var findings []schema.HealthFinding

	connected := make(map[string]bool, len(db.Tables))
	fkByTable := make(map[string][]string)
	for _, r := range db.Relations {
		connected[r.FromTable] = true
		connected[r.ToTable] = true
		if !r.Virtual {
			fkByTable[r.FromTable] = append(fkByTable[r.FromTable], r.FromCol)
		}
	}

	for _, t := range db.Tables {
		hasPK := false
		for _, c := range t.Columns {
			if c.IsPK {
				hasPK = true
				break
			}
		}
		if !hasPK {
			findings = append(findings, schema.HealthFinding{
				TableID:  t.ID,
				Kind:     "no_pk",
				Severity: "warning",
				Message:  fmt.Sprintf("%s has no primary key", t.Name),
			})
		}
		if !connected[t.ID] && len(db.Tables) > 1 {
			findings = append(findings, schema.HealthFinding{
				TableID:  t.ID,
				Kind:     "orphan",
				Severity: "info",
				Message:  fmt.Sprintf("%s has no foreign key relationships", t.Name),
			})
		}

		// Leading indexed columns set (including PK columns).
		leadingIdx := make(map[string]bool)
		for _, c := range t.Columns {
			if c.IsPK || c.IsUnique {
				leadingIdx[strings.ToLower(c.Name)] = true
			}
		}
		for _, idx := range t.Indexes {
			if len(idx.Columns) > 0 {
				leadingIdx[strings.ToLower(idx.Columns[0])] = true
			}
			if idx.Scans == 0 && !idx.IsPK && !idx.IsUnique {
				findings = append(findings, schema.HealthFinding{
					TableID:  t.ID,
					Column:   idx.Name,
					Kind:     "unused_index",
					Severity: "info",
					Message:  fmt.Sprintf("index %s on %s has 0 scans", idx.Name, t.Name),
				})
			}
		}

		// FK without leading index
		seenFK := make(map[string]bool)
		for _, fkCol := range fkByTable[t.ID] {
			low := strings.ToLower(fkCol)
			if seenFK[low] {
				continue
			}
			seenFK[low] = true
			if !leadingIdx[low] {
				findings = append(findings, schema.HealthFinding{
					TableID:  t.ID,
					Column:   fkCol,
					Kind:     "fk_no_index",
					Severity: "warning",
					Message:  fmt.Sprintf("FK %s.%s has no supporting index", t.Name, fkCol),
				})
			}
		}
	}
	return findings
}

// ShortestJoinPath finds the shortest undirected FK path between fromTable and toTable
// and generates a ready-to-copy SELECT ... JOIN SQL statement.
func ShortestJoinPath(db schema.DatabaseSchema, fromTable, toTable string, includeVirtual bool) (schema.JoinPath, bool) {
	if fromTable == toTable {
		return schema.JoinPath{FromTable: fromTable, ToTable: toTable, Tables: []string{fromTable}}, true
	}

	type edge struct {
		next string
		rel  schema.Relation
	}
	adj := make(map[string][]edge)
	for _, r := range db.Relations {
		if r.Virtual && !includeVirtual {
			continue
		}
		adj[r.FromTable] = append(adj[r.FromTable], edge{next: r.ToTable, rel: r})
		adj[r.ToTable] = append(adj[r.ToTable], edge{next: r.FromTable, rel: r})
	}
	for k := range adj {
		sort.Slice(adj[k], func(i, j int) bool {
			return adj[k][i].next < adj[k][j].next
		})
	}

	type prevStep struct {
		parent string
		rel    schema.Relation
	}
	visited := map[string]bool{fromTable: true}
	prev := make(map[string]prevStep)
	queue := []string{fromTable}

	found := false
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == toTable {
			found = true
			break
		}
		for _, e := range adj[cur] {
			if visited[e.next] {
				continue
			}
			visited[e.next] = true
			prev[e.next] = prevStep{parent: cur, rel: e.rel}
			queue = append(queue, e.next)
		}
	}
	if !found {
		return schema.JoinPath{}, false
	}

	// Reconstruct path
	var tables []string
	var rels []schema.Relation
	cur := toTable
	for cur != fromTable {
		tables = append(tables, cur)
		step := prev[cur]
		rels = append(rels, step.rel)
		cur = step.parent
	}
	tables = append(tables, fromTable)

	// Reverse
	for i, j := 0, len(tables)-1; i < j; i, j = i+1, j-1 {
		tables[i], tables[j] = tables[j], tables[i]
	}
	for i, j := 0, len(rels)-1; i < j; i, j = i+1, j-1 {
		rels[i], rels[j] = rels[j], rels[i]
	}

	sqlStr := buildJoinSQL(tables, rels)
	return schema.JoinPath{
		FromTable: fromTable,
		ToTable:   toTable,
		Tables:    tables,
		Relations: rels,
		SQL:       sqlStr,
	}, true
}

func buildJoinSQL(tables []string, rels []schema.Relation) string {
	if len(tables) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SELECT *\nFROM %s", tables[0])
	for i, rel := range rels {
		nextTbl := tables[i+1]
		var leftSide, rightSide string
		if rel.FromTable == nextTbl {
			leftSide = fmt.Sprintf("%s.%s", rel.FromTable, rel.FromCol)
			rightSide = fmt.Sprintf("%s.%s", rel.ToTable, rel.ToCol)
		} else {
			leftSide = fmt.Sprintf("%s.%s", rel.ToTable, rel.ToCol)
			rightSide = fmt.Sprintf("%s.%s", rel.FromTable, rel.FromCol)
		}
		fmt.Fprintf(&b, "\nJOIN %s ON %s = %s", nextTbl, leftSide, rightSide)
	}
	b.WriteString("\nLIMIT 50;")
	return b.String()
}

// DiffSchemas compares base vs target schemas and returns structural table, column, and relation diffs.
func DiffSchemas(base, target schema.DatabaseSchema) schema.SchemaDiff {
	diff := schema.SchemaDiff{
		ModifiedTables: make(map[string]schema.TableDiff),
		TableStatus:    make(map[string]string),
	}

	baseTables := make(map[string]schema.Table, len(base.Tables))
	for _, t := range base.Tables {
		baseTables[t.ID] = t
	}
	targetTables := make(map[string]schema.Table, len(target.Tables))
	for _, t := range target.Tables {
		targetTables[t.ID] = t
	}

	for id, tt := range targetTables {
		bt, ok := baseTables[id]
		if !ok {
			diff.AddedTables = append(diff.AddedTables, id)
			diff.TableStatus[id] = "added"
			continue
		}
		td := diffTable(bt, tt)
		if len(td.AddedCols) > 0 || len(td.RemovedCols) > 0 || len(td.ModifiedCols) > 0 {
			diff.ModifiedTables[id] = td
			diff.TableStatus[id] = "modified"
		}
	}
	for id := range baseTables {
		if _, ok := targetTables[id]; !ok {
			diff.RemovedTables = append(diff.RemovedTables, id)
			diff.TableStatus[id] = "removed"
		}
	}

	relKey := func(r schema.Relation) string {
		return r.FromTable + "." + r.FromCol + "->" + r.ToTable + "." + r.ToCol
	}
	baseRels := make(map[string]bool, len(base.Relations))
	for _, r := range base.Relations {
		if !r.Virtual {
			baseRels[relKey(r)] = true
		}
	}
	targetRels := make(map[string]bool, len(target.Relations))
	for _, r := range target.Relations {
		if !r.Virtual {
			k := relKey(r)
			targetRels[k] = true
			if !baseRels[k] {
				diff.AddedRelations = append(diff.AddedRelations, k)
			}
		}
	}
	for k := range baseRels {
		if !targetRels[k] {
			diff.RemovedRels = append(diff.RemovedRels, k)
		}
	}

	sort.Strings(diff.AddedTables)
	sort.Strings(diff.RemovedTables)
	sort.Strings(diff.AddedRelations)
	sort.Strings(diff.RemovedRels)
	return diff
}

func diffTable(base, target schema.Table) schema.TableDiff {
	var td schema.TableDiff
	bCols := make(map[string]schema.Column, len(base.Columns))
	for _, c := range base.Columns {
		bCols[strings.ToLower(c.Name)] = c
	}
	tCols := make(map[string]schema.Column, len(target.Columns))
	for _, c := range target.Columns {
		tCols[strings.ToLower(c.Name)] = c
	}
	for k, tc := range tCols {
		bc, ok := bCols[k]
		if !ok {
			td.AddedCols = append(td.AddedCols, tc.Name)
			continue
		}
		if !strings.EqualFold(bc.Type, tc.Type) || bc.Nullable != tc.Nullable || bc.IsPK != tc.IsPK {
			td.ModifiedCols = append(td.ModifiedCols, tc.Name)
		}
	}
	for k, bc := range bCols {
		if _, ok := tCols[k]; !ok {
			td.RemovedCols = append(td.RemovedCols, bc.Name)
		}
	}
	sort.Strings(td.AddedCols)
	sort.Strings(td.RemovedCols)
	sort.Strings(td.ModifiedCols)
	return td
}
