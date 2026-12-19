package ddl

import (
	"fmt"
	"sort"
	"strings"

	"relate/internal/schema"
)

// ParseSQL parses PostgreSQL/MySQL/SQLite DDL statements into a canonical DatabaseSchema.
func ParseSQL(sqlText string, name string) (schema.DatabaseSchema, error) {
	if name == "" {
		name = "offline.sql"
	}
	cleaned := stripComments(sqlText)
	stmts := splitStatements(cleaned)

	tables := make(map[string]*schema.Table)
	tableOrder := make([]string, 0)
	var relations []schema.Relation
	relSeen := make(map[string]bool)

	addTable := func(sc, tbl string) *schema.Table {
		if sc == "" {
			sc = "public"
		}
		id := schema.TableID(sc, tbl)
		if existing, ok := tables[id]; ok {
			return existing
		}
		t := &schema.Table{
			ID:     id,
			Schema: sc,
			Name:   tbl,
		}
		tables[id] = t
		tableOrder = append(tableOrder, id)
		return t
	}

	addRel := func(fromTbl, fromCol, toTbl, toCol string) {
		key := fmt.Sprintf("%s.%s->%s.%s", fromTbl, fromCol, toTbl, toCol)
		if relSeen[key] {
			return
		}
		relSeen[key] = true
		relations = append(relations, schema.Relation{
			ID:          fmt.Sprintf("fk_%s_%s_%s", sanitizeID(fromTbl), sanitizeID(fromCol), sanitizeID(toTbl)),
			FromTable:   fromTbl,
			FromCol:     fromCol,
			ToTable:     toTbl,
			ToCol:       toCol,
			Cardinality: "1:N",
		})
	}

	for _, rawStmt := range stmts {
		stmt := strings.TrimSpace(rawStmt)
		if stmt == "" {
			continue
		}
		upper := strings.ToUpper(stmt)
		switch {
		case strings.HasPrefix(upper, "CREATE TABLE") || strings.HasPrefix(upper, "CREATE TEMPORARY TABLE") || strings.HasPrefix(upper, "CREATE UNLOGGED TABLE"):
			parseCreateTable(stmt, addTable, addRel)
		case strings.HasPrefix(upper, "CREATE INDEX") || strings.HasPrefix(upper, "CREATE UNIQUE INDEX"):
			parseCreateIndex(stmt, tables)
		case strings.HasPrefix(upper, "ALTER TABLE"):
			parseAlterTable(stmt, tables, addRel)
		}
	}

	// Mark FK columns & determine 1:1 cardinality when FK column is PK or Unique.
	for i := range relations {
		r := &relations[i]
		if t, ok := tables[r.FromTable]; ok {
			for ci := range t.Columns {
				if strings.EqualFold(t.Columns[ci].Name, r.FromCol) {
					t.Columns[ci].IsFK = true
					if t.Columns[ci].IsPK || t.Columns[ci].IsUnique {
						r.Cardinality = "1:1"
					}
				}
			}
		}
	}

	schemaSet := make(map[string]bool)
	outTables := make([]schema.Table, 0, len(tableOrder))
	for _, id := range tableOrder {
		t := tables[id]
		schemaSet[t.Schema] = true
		outTables = append(outTables, *t)
	}
	schemas := make([]string, 0, len(schemaSet))
	for sc := range schemaSet {
		schemas = append(schemas, sc)
	}
	sort.Strings(schemas)

	return schema.DatabaseSchema{
		Engine:    "ddl",
		Name:      name,
		Schemas:   schemas,
		Tables:    outTables,
		Relations: relations,
	}, nil
}

func parseCreateTable(stmt string, addTable func(sc, tbl string) *schema.Table, addRel func(ft, fc, tt, tc string)) {
	openIdx := strings.IndexByte(stmt, '(')
	closeIdx := strings.LastIndexByte(stmt, ')')
	if openIdx < 0 || closeIdx <= openIdx {
		return
	}
	header := strings.TrimSpace(stmt[:openIdx])
	body := stmt[openIdx+1 : closeIdx]

	// Extract table name from header (last token after CREATE [TEMP|UNLOGGED] TABLE [IF NOT EXISTS]).
	tokens := strings.Fields(header)
	if len(tokens) == 0 {
		return
	}
	sc, tbl := splitQualifiedName(tokens[len(tokens)-1])
	if tbl == "" {
		return
	}
	t := addTable(sc, tbl)

	parts := splitTopLevelCSV(body)
	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		up := strings.ToUpper(part)

		// Table-level PRIMARY KEY (...)
		if strings.HasPrefix(up, "PRIMARY KEY") || (strings.HasPrefix(up, "CONSTRAINT") && strings.Contains(up, "PRIMARY KEY")) {
			cols := extractParenList(part, "PRIMARY KEY")
			markCols(t, cols, true, false)
			continue
		}
		// Table-level UNIQUE (...)
		if strings.HasPrefix(up, "UNIQUE") || (strings.HasPrefix(up, "CONSTRAINT") && strings.Contains(up, "UNIQUE")) {
			cols := extractParenList(part, "UNIQUE")
			markCols(t, cols, false, true)
			continue
		}
		// Table-level FOREIGN KEY (col) REFERENCES target(col)
		if strings.HasPrefix(up, "FOREIGN KEY") || (strings.HasPrefix(up, "CONSTRAINT") && strings.Contains(up, "FOREIGN KEY")) {
			fCols := extractParenList(part, "FOREIGN KEY")
			refSc, refTbl, refCols := parseReferences(part, t.Schema)
			if len(fCols) > 0 && refTbl != "" {
				toID := schema.TableID(refSc, refTbl)
				toCol := "id"
				if len(refCols) > 0 {
					toCol = refCols[0]
				}
				addRel(t.ID, fCols[0], toID, toCol)
			}
			continue
		}
		// Skip CHECK / KEY / INDEX clauses inside CREATE TABLE (MySQL).
		if strings.HasPrefix(up, "CHECK") || strings.HasPrefix(up, "KEY ") || strings.HasPrefix(up, "INDEX ") || strings.HasPrefix(up, "CONSTRAINT") {
			continue
		}

		// Column definition: name type [constraints...]
		col := parseColumnDef(part, t.Schema, t.ID, addRel)
		if col.Name != "" {
			t.Columns = append(t.Columns, col)
		}
	}
}

func parseColumnDef(part, defaultSchema, tableID string, addRel func(ft, fc, tt, tc string)) schema.Column {
	fields := splitFieldsRespectParens(part)
	if len(fields) < 2 {
		return schema.Column{}
	}
	colName := unquoteIdent(fields[0])
	colType := fields[1]
	// Handle multi-word types like "DOUBLE PRECISION", "CHARACTER VARYING(255)", "TIMESTAMP WITH TIME ZONE".
	restIdx := 2
	if restIdx < len(fields) {
		upType := strings.ToUpper(colType)
		upNext := strings.ToUpper(fields[restIdx])
		if (upType == "DOUBLE" && upNext == "PRECISION") ||
			(upType == "CHARACTER" && strings.HasPrefix(upNext, "VARYING")) ||
			(upType == "TIMESTAMP" && (upNext == "WITH" || upNext == "WITHOUT")) {
			colType += " " + fields[restIdx]
			restIdx++
			if upNext == "WITH" || upNext == "WITHOUT" {
				for restIdx < len(fields) && (strings.EqualFold(fields[restIdx], "TIME") || strings.EqualFold(fields[restIdx], "ZONE")) {
					colType += " " + fields[restIdx]
					restIdx++
				}
			}
		}
	}

	rest := strings.Join(fields[restIdx:], " ")
	upRest := strings.ToUpper(rest)
	col := schema.Column{
		Name:     colName,
		Type:     strings.ToLower(colType),
		Nullable: !strings.Contains(upRest, "NOT NULL"),
		IsPK:     strings.Contains(upRest, "PRIMARY KEY"),
		IsUnique: strings.Contains(upRest, "UNIQUE"),
	}
	if col.IsPK {
		col.Nullable = false
	}

	if idx := strings.Index(upRest, "REFERENCES"); idx >= 0 {
		refSc, refTbl, refCols := parseReferences(rest[idx:], defaultSchema)
		if refTbl != "" {
			toCol := "id"
			if len(refCols) > 0 {
				toCol = refCols[0]
			}
			col.IsFK = true
			addRel(tableID, col.Name, schema.TableID(refSc, refTbl), toCol)
		}
	}
	return col
}

func parseCreateIndex(stmt string, tables map[string]*schema.Table) {
	up := strings.ToUpper(stmt)
	isUnique := strings.Contains(up, "UNIQUE INDEX")
	onIdx := strings.Index(up, " ON ")
	if onIdx < 0 {
		return
	}
	beforeOn := strings.Fields(stmt[:onIdx])
	idxName := "idx"
	if len(beforeOn) > 0 {
		idxName = unquoteIdent(beforeOn[len(beforeOn)-1])
	}
	afterOn := strings.TrimSpace(stmt[onIdx+4:])
	parenIdx := strings.IndexByte(afterOn, '(')
	if parenIdx < 0 {
		return
	}
	tblToken := strings.TrimSpace(afterOn[:parenIdx])
	// Strip optional USING btree
	if usingIdx := strings.Index(strings.ToUpper(tblToken), " USING "); usingIdx >= 0 {
		tblToken = strings.TrimSpace(tblToken[:usingIdx])
	}
	sc, tbl := splitQualifiedName(tblToken)
	id := schema.TableID(sc, tbl)
	t, ok := tables[id]
	if !ok {
		return
	}
	cols := extractParenList(afterOn[parenIdx:], "")
	if len(cols) == 0 {
		return
	}
	t.Indexes = append(t.Indexes, schema.Index{
		Name:     idxName,
		Columns:  cols,
		IsUnique: isUnique,
		Scans:    -1,
	})
}

func parseAlterTable(stmt string, tables map[string]*schema.Table, addRel func(ft, fc, tt, tc string)) {
	up := strings.ToUpper(stmt)
	fields := strings.Fields(stmt)
	if len(fields) < 4 {
		return
	}
	// ALTER TABLE [ONLY] name ...
	idx := 2
	if strings.EqualFold(fields[idx], "ONLY") && idx+1 < len(fields) {
		idx++
	}
	sc, tbl := splitQualifiedName(fields[idx])
	fromID := schema.TableID(sc, tbl)

	if strings.Contains(up, "FOREIGN KEY") && strings.Contains(up, "REFERENCES") {
		fCols := extractParenList(stmt, "FOREIGN KEY")
		refSc, refTbl, refCols := parseReferences(stmt, sc)
		if len(fCols) > 0 && refTbl != "" {
			toCol := "id"
			if len(refCols) > 0 {
				toCol = refCols[0]
			}
			addRel(fromID, fCols[0], schema.TableID(refSc, refTbl), toCol)
		}
	} else if strings.Contains(up, "PRIMARY KEY") {
		if t, ok := tables[fromID]; ok {
			cols := extractParenList(stmt, "PRIMARY KEY")
			markCols(t, cols, true, false)
		}
	}
}

func parseReferences(s, defaultSchema string) (sc, tbl string, cols []string) {
	up := strings.ToUpper(s)
	idx := strings.Index(up, "REFERENCES")
	if idx < 0 {
		return "", "", nil
	}
	rest := strings.TrimSpace(s[idx+len("REFERENCES"):])
	paren := strings.IndexByte(rest, '(')
	var targetTok string
	if paren >= 0 {
		targetTok = strings.TrimSpace(rest[:paren])
		cols = extractParenList(rest[paren:], "")
	} else {
		f := strings.Fields(rest)
		if len(f) > 0 {
			targetTok = f[0]
		}
	}
	sc, tbl = splitQualifiedName(targetTok)
	if sc == "" {
		sc = defaultSchema
	}
	return sc, tbl, cols
}

func extractParenList(s, afterKeyword string) []string {
	sub := s
	if afterKeyword != "" {
		idx := strings.Index(strings.ToUpper(s), strings.ToUpper(afterKeyword))
		if idx < 0 {
			return nil
		}
		sub = s[idx+len(afterKeyword):]
	}
	open := strings.IndexByte(sub, '(')
	if open < 0 {
		return nil
	}
	close := strings.IndexByte(sub[open+1:], ')')
	if close < 0 {
		return nil
	}
	raw := strings.Split(sub[open+1:open+1+close], ",")
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		f := strings.Fields(strings.TrimSpace(r))
		if len(f) > 0 {
			out = append(out, unquoteIdent(f[0]))
		}
	}
	return out
}

func markCols(t *schema.Table, cols []string, pk, uniq bool) {
	for _, c := range cols {
		for i := range t.Columns {
			if strings.EqualFold(t.Columns[i].Name, c) {
				if pk {
					t.Columns[i].IsPK = true
					t.Columns[i].Nullable = false
				}
				if uniq {
					t.Columns[i].IsUnique = true
				}
			}
		}
	}
}

func splitQualifiedName(tok string) (string, string) {
	tok = strings.TrimSpace(tok)
	tok = strings.TrimRight(tok, ";")
	if dot := strings.IndexByte(tok, '.'); dot >= 0 {
		return unquoteIdent(tok[:dot]), unquoteIdent(tok[dot+1:])
	}
	return "public", unquoteIdent(tok)
}

func unquoteIdent(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "\"`[]")
	return s
}

func sanitizeID(s string) string {
	return strings.NewReplacer(".", "_", " ", "_", "-", "_").Replace(s)
}

func stripComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inSingle := false
	for i := 0; i < len(src); i++ {
		if inSingle {
			b.WriteByte(src[i])
			if src[i] == '\'' {
				if i+1 < len(src) && src[i+1] == '\'' {
					i++
					b.WriteByte(src[i])
				} else {
					inSingle = false
				}
			}
			continue
		}
		if src[i] == '\'' {
			inSingle = true
			b.WriteByte(src[i])
			continue
		}
		if src[i] == '-' && i+1 < len(src) && src[i+1] == '-' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
			continue
		}
		if src[i] == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(src[i])
	}
	return b.String()
}

func splitStatements(src string) []string {
	var out []string
	var cur strings.Builder
	inSingle := false
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inSingle {
			cur.WriteByte(ch)
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if ch == '\'' {
			inSingle = true
			cur.WriteByte(ch)
			continue
		}
		if ch == ';' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitTopLevelCSV(src string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	inSingle := false
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inSingle {
			cur.WriteByte(ch)
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
			cur.WriteByte(ch)
		case '(':
			depth++
			cur.WriteByte(ch)
		case ')':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ',':
			if depth == 0 {
				out = append(out, cur.String())
				cur.Reset()
			} else {
				cur.WriteByte(ch)
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitFieldsRespectParens(src string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if ch == '(' {
			depth++
			cur.WriteByte(ch)
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
			continue
		}
		if depth == 0 && (ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r') {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}
