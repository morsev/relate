package render

import (
	"fmt"
	"strings"

	"relate/internal/schema"
)

// RenderMermaidERD exports a DatabaseSchema as a Mermaid erDiagram string.
func RenderMermaidERD(db schema.DatabaseSchema) string {
	var b strings.Builder
	b.WriteString("erDiagram\n")
	for _, t := range db.Tables {
		name := sanitizeMermaid(t.Name)
		fmt.Fprintf(&b, "    %s {\n", name)
		for _, c := range t.Columns {
			typ := strings.ReplaceAll(c.Type, " ", "_")
			if typ == "" {
				typ = "text"
			}
			var tags []string
			if c.IsPK {
				tags = append(tags, "PK")
			}
			if c.IsFK {
				tags = append(tags, "FK")
			}
			if c.IsUnique && !c.IsPK {
				tags = append(tags, "UK")
			}
			tagStr := ""
			if len(tags) > 0 {
				tagStr = " " + strings.Join(tags, ",")
			}
			fmt.Fprintf(&b, "        %s %s%s\n", typ, sanitizeMermaid(c.Name), tagStr)
		}
		b.WriteString("    }\n")
	}
	for _, r := range db.Relations {
		from := sanitizeMermaid(shortTable(r.FromTable))
		to := sanitizeMermaid(shortTable(r.ToTable))
		sym := "}o--||"
		if r.Cardinality == "1:1" {
			sym = "|o--||"
		}
		if r.Virtual {
			sym = "}o..||"
		}
		fmt.Fprintf(&b, "    %s %s %s : %q\n", from, sym, to, r.FromCol)
	}
	return b.String()
}

func shortTable(id string) string {
	if idx := strings.LastIndexByte(id, '.'); idx >= 0 {
		return id[idx+1:]
	}
	return id
}

func sanitizeMermaid(s string) string {
	return strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(s)
}
