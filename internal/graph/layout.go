package graph

import (
	"math"
	"sort"

	"relate/internal/schema"
)

const (
	CardWidth      = 264.0
	CardHeaderH    = 38.0
	CardRowH       = 23.0
	CardFooterPad  = 10.0
	CardGapX       = 88.0
	CardGapY       = 54.0
	ClusterPad     = 36.0
	ClusterHeaderH = 34.0
	ClusterGap     = 96.0
	MaxVisibleCols = 24
)

// CardHeight computes the world-space height of a table card.
func CardHeight(colCount int) float64 {
	n := colCount
	if n > MaxVisibleCols {
		n = MaxVisibleCols + 1 // "+N more" row
	}
	if n < 1 {
		n = 1
	}
	return CardHeaderH + float64(n)*CardRowH + CardFooterPad
}

// ColumnAnchorY returns the world-space Y center of a column row inside a card.
func ColumnAnchorY(cardY float64, t schema.Table, colName string) float64 {
	for i, c := range t.Columns {
		if c.Name == colName {
			idx := i
			if idx >= MaxVisibleCols {
				idx = MaxVisibleCols
			}
			return cardY + CardHeaderH + float64(idx)*CardRowH + CardRowH/2
		}
	}
	return cardY + CardHeaderH/2
}

// SchemaCluster is a bounding region around all tables belonging to a SQL schema.
type SchemaCluster struct {
	Name  string  `json:"name"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Count int     `json:"count"`
}

// ComputeLayout computes deterministic Schema-Clustered Layered positions for all tables,
// preserving any user-saved coordinates from savedPos.
func ComputeLayout(db schema.DatabaseSchema, savedPos map[string]Vec2) (map[string]Rect, []SchemaCluster) {
	// Group tables by schema.
	bySchema := make(map[string][]schema.Table)
	for _, t := range db.Tables {
		sc := t.Schema
		if sc == "" {
			sc = "public"
		}
		bySchema[sc] = append(bySchema[sc], t)
	}

	schemaNames := make([]string, 0, len(bySchema))
	for sc := range bySchema {
		schemaNames = append(schemaNames, sc)
	}
	sort.Strings(schemaNames)

	// Build outgoing FK adjacency for layering (referenced tables to the left, referencing to the right).
	refs := make(map[string][]string, len(db.Tables))
	inDeg := make(map[string]int, len(db.Tables))
	for _, r := range db.Relations {
		if r.FromTable == r.ToTable {
			continue
		}
		refs[r.ToTable] = append(refs[r.ToTable], r.FromTable)
		inDeg[r.FromTable]++
	}

	rects := make(map[string]Rect, len(db.Tables))
	clusters := make([]SchemaCluster, 0, len(schemaNames))

	// Arrange schema clusters in a balanced grid (sqrt(N) columns).
	clusterCols := int(math.Ceil(math.Sqrt(float64(len(schemaNames)))))
	if clusterCols < 1 {
		clusterCols = 1
	}

	type laidCluster struct {
		name  string
		w, h  float64
		count int
		local map[string]Rect
	}
	laid := make([]laidCluster, 0, len(schemaNames))

	for _, sc := range schemaNames {
		tbls := bySchema[sc]
		sort.Slice(tbls, func(i, j int) bool {
			// Higher-referenced hub tables first, then alphabetical.
			di := len(refs[tbls[i].ID])
			dj := len(refs[tbls[j].ID])
			if di != dj {
				return di > dj
			}
			return tbls[i].Name < tbls[j].Name
		})

		// Assign layers via BFS depth from root tables inside this schema.
		inSchema := make(map[string]bool, len(tbls))
		for _, t := range tbls {
			inSchema[t.ID] = true
		}
		layerOf := make(map[string]int, len(tbls))
		maxLayer := 0
		for _, t := range tbls {
			layerOf[t.ID] = -1
		}
		var q []string
		for _, t := range tbls {
			if inDeg[t.ID] == 0 {
				layerOf[t.ID] = 0
				q = append(q, t.ID)
			}
		}
		for len(q) > 0 {
			cur := q[0]
			q = q[1:]
			for _, nxt := range refs[cur] {
				if !inSchema[nxt] {
					continue
				}
				if layerOf[nxt] == -1 {
					layerOf[nxt] = layerOf[cur] + 1
					if layerOf[nxt] > maxLayer {
						maxLayer = layerOf[nxt]
					}
					q = append(q, nxt)
				}
			}
		}
		// Any cyclic or remaining tables go into a compact grid layer.
		for _, t := range tbls {
			if layerOf[t.ID] == -1 {
				layerOf[t.ID] = 0
			}
		}

		// Cap columns per cluster so huge schemas stay compact instead of infinitely wide/tall.
		layers := make([][]schema.Table, maxLayer+1)
		for _, t := range tbls {
			l := layerOf[t.ID]
			layers[l] = append(layers[l], t)
		}

		// Re-bucket into columns of reasonable height for large schemas.
		maxPerCol := int(math.Ceil(math.Sqrt(float64(len(tbls)))))
		if maxPerCol < 4 {
			maxPerCol = 4
		}
		if maxPerCol > 12 {
			maxPerCol = 12
		}

		var cols [][]schema.Table
		for _, layerTbls := range layers {
			for i := 0; i < len(layerTbls); i += maxPerCol {
				end := i + maxPerCol
				if end > len(layerTbls) {
					end = len(layerTbls)
				}
				cols = append(cols, layerTbls[i:end])
			}
		}

		local := make(map[string]Rect, len(tbls))
		maxW, maxH := 0.0, 0.0
		for ci, colTbls := range cols {
			x := ClusterPad + float64(ci)*(CardWidth+CardGapX)
			y := ClusterPad + ClusterHeaderH
			for _, t := range colTbls {
				h := CardHeight(len(t.Columns))
				local[t.ID] = Rect{X: x, Y: y, W: CardWidth, H: h}
				if x+CardWidth > maxW {
					maxW = x + CardWidth
				}
				if y+h > maxH {
					maxH = y + h
				}
				y += h + CardGapY
			}
		}
		laid = append(laid, laidCluster{
			name:  sc,
			w:     maxW + ClusterPad,
			h:     maxH + ClusterPad,
			count: len(tbls),
			local: local,
		})
	}

	// Place clusters in rows.
	curX, curY, rowH := 0.0, 0.0, 0.0
	for i, cl := range laid {
		if i > 0 && i%clusterCols == 0 {
			curX = 0
			curY += rowH + ClusterGap
			rowH = 0
		}
		for id, r := range cl.local {
			px := curX + r.X
			py := curY + r.Y
			if saved, ok := savedPos[id]; ok {
				px = saved.X
				py = saved.Y
			}
			rects[id] = Rect{X: px, Y: py, W: r.W, H: r.H}
		}
		clusters = append(clusters, SchemaCluster{
			Name:  cl.name,
			X:     curX,
			Y:     curY,
			W:     cl.w,
			H:     cl.h,
			Count: cl.count,
		})
		curX += cl.w + ClusterGap
		if cl.h > rowH {
			rowH = cl.h
		}
	}

	return rects, clusters
}
