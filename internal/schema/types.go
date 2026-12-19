package schema

// DatabaseSchema is the canonical, driver-agnostic representation of a SQL database.
type DatabaseSchema struct {
	Engine    string          `json:"engine"`
	Name      string          `json:"name"`
	Schemas   []string        `json:"schemas"`
	Tables    []Table         `json:"tables"`
	Relations []Relation      `json:"relations"`
	Health    []HealthFinding `json:"health,omitempty"`
}

// Table represents a relational table or view in a schema.
type Table struct {
	ID          string   `json:"id"` // canonical "schema.table"
	Schema      string   `json:"schema"`
	Name        string   `json:"name"`
	RowEstimate int64    `json:"rowEstimate"`
	SizeBytes   int64    `json:"sizeBytes"`
	Columns     []Column `json:"columns"`
	Indexes     []Index  `json:"indexes,omitempty"`
}

// Column describes a single table column.
type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	IsPK     bool   `json:"isPk,omitempty"`
	IsFK     bool   `json:"isFk,omitempty"`
	IsUnique bool   `json:"isUnique,omitempty"`
	Default  string `json:"default,omitempty"`
}

// Index describes a table index and optional usage statistics from catalog metadata.
type Index struct {
	Name     string   `json:"name"`
	Columns  []string `json:"columns"`
	IsUnique bool     `json:"isUnique,omitempty"`
	IsPK     bool     `json:"isPk,omitempty"`
	Scans    int64    `json:"scans"` // -1 when unavailable from engine
}

// Relation represents a foreign key or inferred virtual relation between two columns.
type Relation struct {
	ID          string `json:"id"`
	FromTable   string `json:"fromTable"`
	FromCol     string `json:"fromCol"`
	ToTable     string `json:"toTable"`
	ToCol       string `json:"toCol"`
	Cardinality string `json:"cardinality"` // "1:1" or "1:N"
	Virtual     bool   `json:"virtual,omitempty"`
}

// HealthFinding is a zero-cost catalog diagnostic for a table, column, or index.
type HealthFinding struct {
	TableID  string `json:"tableId"`
	Column   string `json:"column,omitempty"`
	Kind     string `json:"kind"`     // "fk_no_index" | "no_pk" | "orphan" | "unused_index"
	Severity string `json:"severity"` // "info" | "warning"
	Message  string `json:"message"`
}

// JoinPath represents the shortest FK path between two tables and a generated SELECT query.
type JoinPath struct {
	FromTable string     `json:"fromTable"`
	ToTable   string     `json:"toTable"`
	Tables    []string   `json:"tables"`
	Relations []Relation `json:"relations"`
	SQL       string     `json:"sql"`
}

// SchemaDiff describes structural differences between two DatabaseSchema snapshots.
type SchemaDiff struct {
	AddedTables    []string             `json:"addedTables,omitempty"`
	RemovedTables  []string             `json:"removedTables,omitempty"`
	ModifiedTables map[string]TableDiff `json:"modifiedTables,omitempty"`
	AddedRelations []string             `json:"addedRelations,omitempty"`
	RemovedRels    []string             `json:"removedRelations,omitempty"`
	TableStatus    map[string]string    `json:"tableStatus,omitempty"` // "added" | "removed" | "modified"
}

// TableDiff captures column-level changes inside a modified table.
type TableDiff struct {
	AddedCols    []string `json:"addedCols,omitempty"`
	RemovedCols  []string `json:"removedCols,omitempty"`
	ModifiedCols []string `json:"modifiedCols,omitempty"`
}

// LineageGraph represents a 1-record real data graph across parent FKs and child rows.
type LineageGraph struct {
	RootID string        `json:"rootId"`
	Nodes  []LineageNode `json:"nodes"`
	Edges  []LineageEdge `json:"edges"`
}

// LineageNode is a single concrete database row in a Record Lineage graph.
type LineageNode struct {
	ID      string         `json:"id"` // "schema.table#pkVal"
	TableID string         `json:"tableId"`
	PKCol   string         `json:"pkCol"`
	PKVal   any            `json:"pkVal"`
	Preview map[string]any `json:"preview"`
	Depth   int            `json:"depth"`
}

// LineageEdge links two concrete records along a foreign key.
type LineageEdge struct {
	FromID  string `json:"fromId"`
	ToID    string `json:"toId"`
	FromCol string `json:"fromCol"`
	ToCol   string `json:"toCol"`
}

// TableID returns the canonical "schema.table" identifier.
func TableID(schemaName, tableName string) string {
	if schemaName == "" {
		return "public." + tableName
	}
	return schemaName + "." + tableName
}
