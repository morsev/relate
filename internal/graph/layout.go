package graph

import (
	"math"
	"sort"
	"strings"

	"relate/internal/schema"
)

// LayoutMode selects how tables are organized on the infinite canvas.
type LayoutMode string

const (
	LayoutDomain LayoutMode = "domain" // Automatic semantic domain / community islands (ideal for 20-200 tables in one schema)
	LayoutFlow   LayoutMode = "flow"   // Left-to-right FK dependency hierarchy
	LayoutRadial LayoutMode = "radial" // High-degree hub tables in core rings, satellites & orphans outside
	LayoutGrid   LayoutMode = "grid"   // Ultra-compact catalog grid
	LayoutSchema LayoutMode = "schema" // Strict SQL schema clusters (public, auth, billing, main...)
)

// NormalizeLayoutMode returns a valid LayoutMode, defaulting to LayoutDomain.
func NormalizeLayoutMode(m string) LayoutMode {
	switch LayoutMode(strings.ToLower(strings.TrimSpace(m))) {
	case LayoutDomain:
		return LayoutDomain
	case LayoutFlow:
		return LayoutFlow
	case LayoutRadial:
		return LayoutRadial
	case LayoutGrid:
		return LayoutGrid
	case LayoutSchema:
		return LayoutSchema
	default:
		return LayoutDomain
	}
}

const (
	CardWidth      = 264.0
	CardHeaderH    = 38.0
	CardRowH       = 23.0
	CardFooterPad  = 10.0
	CardGapX       = 88.0
	CardGapY       = 52.0
	ClusterPad     = 34.0
	ClusterHeaderH = 38.0
	ClusterGap     = 84.0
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

// SchemaCluster is a bounding region around a group of related tables (domain, schema, or standalone).
type SchemaCluster struct {
	Name  string  `json:"name"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Count int     `json:"count"`
}

// ComputeLayout computes the default (Domain Clustered) layout while respecting savedPos.
func ComputeLayout(db schema.DatabaseSchema, savedPos map[string]Vec2) (map[string]Rect, []SchemaCluster) {
	return ComputeLayoutMode(db, LayoutDomain, savedPos)
}

// ComputeLayoutMode computes deterministic positions for all tables using the selected LayoutMode.
func ComputeLayoutMode(db schema.DatabaseSchema, mode LayoutMode, savedPos map[string]Vec2) (map[string]Rect, []SchemaCluster) {
	mode = NormalizeLayoutMode(string(mode))
	if len(db.Tables) == 0 {
		return map[string]Rect{}, nil
	}

	var rects map[string]Rect
	var clusters []SchemaCluster

	switch mode {
	case LayoutFlow:
		rects, clusters = layoutFlow(db)
	case LayoutRadial:
		rects, clusters = layoutRadial(db)
	case LayoutGrid:
		rects, clusters = layoutGrid(db)
	case LayoutSchema:
		rects, clusters = layoutByGroups(db, groupBySQLSchema(db))
	default:
		rects, clusters = layoutByGroups(db, groupByDomain(db))
	}

	if len(savedPos) > 0 {
		for id, r := range rects {
			if saved, ok := savedPos[id]; ok {
				r.X = saved.X
				r.Y = saved.Y
				rects[id] = r
			}
		}
	}
	return rects, clusters
}

type tableGroup struct {
	name   string
	tables []schema.Table
}

func groupBySQLSchema(db schema.DatabaseSchema) []tableGroup {
	bySchema := make(map[string][]schema.Table)
	for _, t := range db.Tables {
		sc := t.Schema
		if sc == "" {
			sc = "public"
		}
		bySchema[sc] = append(bySchema[sc], t)
	}
	names := make([]string, 0, len(bySchema))
	for k := range bySchema {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]tableGroup, 0, len(names))
	for _, n := range names {
		out = append(out, tableGroup{name: n, tables: bySchema[n]})
	}
	return out
}

// groupByDomain partitions tables into semantic domain clusters using:
// 1) Shared underscore prefixes (e.g. order_*, user_*, billing_*)
// 2) Connected FK community detection around high-degree hub tables (capped for 60+ table clarity)
// 3) Dedicated "standalone" cluster for unlinked/orphan tables.
func groupByDomain(db schema.DatabaseSchema) []tableGroup {
	// Build undirected adjacency and degree map.
	adj := make(map[string][]string, len(db.Tables))
	deg := make(map[string]int, len(db.Tables))
	byID := make(map[string]schema.Table, len(db.Tables))
	for _, t := range db.Tables {
		byID[t.ID] = t
	}
	for _, r := range db.Relations {
		if r.FromTable == r.ToTable {
			continue
		}
		if _, ok := byID[r.FromTable]; !ok {
			continue
		}
		if _, ok := byID[r.ToTable]; !ok {
			continue
		}
		adj[r.FromTable] = append(adj[r.FromTable], r.ToTable)
		adj[r.ToTable] = append(adj[r.ToTable], r.FromTable)
		deg[r.FromTable]++
		deg[r.ToTable]++
	}

	// Count underscore prefixes (e.g. "order" from "order_items", "orders" normalized to singular stem).
	prefixCount := make(map[string]int)
	prefixOf := make(map[string]string, len(db.Tables))
	for _, t := range db.Tables {
		p := tableStem(t.Name)
		prefixOf[t.ID] = p
		prefixCount[p]++
	}

	domainOf := make(map[string]string, len(db.Tables))
	domainSize := make(map[string]int)

	// Cap domain size dynamically so 60-table single-schema DBs split into readable 6-10 table islands.
	maxDomainSize := 10
	if len(db.Tables) <= 12 {
		maxDomainSize = 4
	} else if len(db.Tables) >= 80 {
		maxDomainSize = 12
	}

	// Pass 1: Separate standalone (zero-FK) tables unless they share a strong 2+ table prefix.
	var connected []schema.Table
	for _, t := range db.Tables {
		if deg[t.ID] == 0 {
			p := prefixOf[t.ID]
			if prefixCount[p] >= 2 {
				domainOf[t.ID] = p
				domainSize[p]++
			} else {
				domainOf[t.ID] = "standalone"
				domainSize["standalone"]++
			}
			continue
		}
		connected = append(connected, t)
	}

	// Pass 2: Assign connected tables sharing a strong prefix (>=2 tables).
	for _, t := range connected {
		p := prefixOf[t.ID]
		if prefixCount[p] >= 2 && domainSize[p] < maxDomainSize {
			domainOf[t.ID] = p
			domainSize[p]++
		}
	}

	// Pass 3: Sort remaining connected tables by degree descending (hubs seed domains first).
	sort.Slice(connected, func(i, j int) bool {
		di, dj := deg[connected[i].ID], deg[connected[j].ID]
		if di != dj {
			return di > dj
		}
		return connected[i].Name < connected[j].Name
	})

	for _, t := range connected {
		if domainOf[t.ID] != "" {
			continue
		}
		// Prefer joining an adjacent neighbor's domain if it has room.
		bestDomain := ""
		bestScore := -1
		for _, nb := range adj[t.ID] {
			d := domainOf[nb]
			if d == "" || d == "standalone" || domainSize[d] >= maxDomainSize {
				continue
			}
			score := deg[nb]*10 - domainSize[d]
			if score > bestScore {
				bestScore = score
				bestDomain = d
			}
		}
		if bestDomain == "" {
			bestDomain = tableStem(t.Name)
			if bestDomain == "" {
				bestDomain = t.Name
			}
		}
		domainOf[t.ID] = bestDomain
		domainSize[bestDomain]++
	}

	// Group into buckets.
	buckets := make(map[string][]schema.Table)
	for _, t := range db.Tables {
		d := domainOf[t.ID]
		if d == "" {
			d = "core"
		}
		buckets[d] = append(buckets[d], t)
	}

	// Merge tiny 1-table non-standalone buckets into their strongest neighbor if possible.
	for d, tbls := range buckets {
		if d == "standalone" || len(tbls) != 1 {
			continue
		}
		t := tbls[0]
		target := ""
		for _, nb := range adj[t.ID] {
			nd := domainOf[nb]
			if nd != "" && nd != d && nd != "standalone" && len(buckets[nd]) < maxDomainSize+2 {
				target = nd
				break
			}
		}
		if target != "" {
			buckets[target] = append(buckets[target], t)
			domainOf[t.ID] = target
			delete(buckets, d)
		}
	}

	names := make([]string, 0, len(buckets))
	for k := range buckets {
		names = append(names, k)
	}
	// Largest domains first, "standalone" always last.
	sort.Slice(names, func(i, j int) bool {
		if names[i] == "standalone" {
			return false
		}
		if names[j] == "standalone" {
			return true
		}
		if len(buckets[names[i]]) != len(buckets[names[j]]) {
			return len(buckets[names[i]]) > len(buckets[names[j]])
		}
		return names[i] < names[j]
	})

	out := make([]tableGroup, 0, len(names))
	for _, n := range names {
		out = append(out, tableGroup{name: n, tables: buckets[n]})
	}
	return out
}

func tableStem(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return ""
	}
	if idx := strings.IndexByte(low, '_'); idx > 1 {
		low = low[:idx]
	}
	if len(low) > 3 && strings.HasSuffix(low, "ies") {
		return low[:len(low)-3] + "y"
	}
	if len(low) > 3 && strings.HasSuffix(low, "s") && !strings.HasSuffix(low, "ss") && !strings.HasSuffix(low, "us") {
		return low[:len(low)-1]
	}
	return low
}

// layoutByGroups lays out each group internally with FK layering, then packs groups in a balanced 2D shelf.
func layoutByGroups(db schema.DatabaseSchema, groups []tableGroup) (map[string]Rect, []SchemaCluster) {
	refs := make(map[string][]string, len(db.Tables))
	inDeg := make(map[string]int, len(db.Tables))
	for _, r := range db.Relations {
		if r.FromTable == r.ToTable {
			continue
		}
		refs[r.ToTable] = append(refs[r.ToTable], r.FromTable)
		inDeg[r.FromTable]++
	}

	type laidCluster struct {
		name  string
		w, h  float64
		count int
		local map[string]Rect
	}

	laid := make([]laidCluster, 0, len(groups))
	for _, grp := range groups {
		tbls := append([]schema.Table(nil), grp.tables...)
		local, w, h := layoutLayeredSubgroup(tbls, refs, inDeg)
		laid = append(laid, laidCluster{
			name:  grp.name,
			w:     w,
			h:     h,
			count: len(tbls),
			local: local,
		})
	}

	// Balanced 2D shelf packing (~1.45 aspect ratio for widescreen monitors).
	clusterCols := int(math.Ceil(math.Sqrt(float64(len(laid)) * 1.35)))
	if clusterCols < 1 {
		clusterCols = 1
	}

	rects := make(map[string]Rect, len(db.Tables))
	clusters := make([]SchemaCluster, 0, len(laid))

	curX, curY, rowH := 0.0, 0.0, 0.0
	for i, cl := range laid {
		if i > 0 && i%clusterCols == 0 {
			curX = 0
			curY += rowH + ClusterGap
			rowH = 0
		}
		for id, r := range cl.local {
			rects[id] = Rect{X: curX + r.X, Y: curY + r.Y, W: r.W, H: r.H}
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

func layoutLayeredSubgroup(tbls []schema.Table, refs map[string][]string, inDeg map[string]int) (map[string]Rect, float64, float64) {
	sort.Slice(tbls, func(i, j int) bool {
		di, dj := len(refs[tbls[i].ID]), len(refs[tbls[j].ID])
		if di != dj {
			return di > dj
		}
		return tbls[i].Name < tbls[j].Name
	})

	inSet := make(map[string]bool, len(tbls))
	localIn := make(map[string]int, len(tbls))
	for _, t := range tbls {
		inSet[t.ID] = true
	}
	for _, t := range tbls {
		for _, child := range refs[t.ID] {
			if inSet[child] {
				localIn[child]++
			}
		}
	}

	layerOf := make(map[string]int, len(tbls))
	for _, t := range tbls {
		layerOf[t.ID] = -1
	}
	var q []string
	for _, t := range tbls {
		if localIn[t.ID] == 0 {
			layerOf[t.ID] = 0
			q = append(q, t.ID)
		}
	}
	maxLayer := 0
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		for _, nxt := range refs[cur] {
			if !inSet[nxt] {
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
	for _, t := range tbls {
		if layerOf[t.ID] == -1 {
			layerOf[t.ID] = 0
		}
	}

	layers := make([][]schema.Table, maxLayer+1)
	for _, t := range tbls {
		layers[layerOf[t.ID]] = append(layers[layerOf[t.ID]], t)
	}

	maxPerCol := int(math.Ceil(math.Sqrt(float64(len(tbls)))))
	if maxPerCol < 3 {
		maxPerCol = 3
	}
	if maxPerCol > 7 {
		maxPerCol = 7
	}

	var cols [][]schema.Table
	for _, lt := range layers {
		for i := 0; i < len(lt); i += maxPerCol {
			end := i + maxPerCol
			if end > len(lt) {
				end = len(lt)
			}
			cols = append(cols, lt[i:end])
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
	return local, maxW + ClusterPad, maxH + ClusterPad
}

// layoutFlow arranges all tables globally left-to-right by FK dependency depth (no giant schema box),
// wrapping deep layers cleanly so 60+ tables remain scannable.
func layoutFlow(db schema.DatabaseSchema) (map[string]Rect, []SchemaCluster) {
	refs := make(map[string][]string, len(db.Tables))
	inDeg := make(map[string]int, len(db.Tables))
	for _, r := range db.Relations {
		if r.FromTable == r.ToTable {
			continue
		}
		refs[r.ToTable] = append(refs[r.ToTable], r.FromTable)
		inDeg[r.FromTable]++
	}

	tbls := append([]schema.Table(nil), db.Tables...)
	local, _, _ := layoutLayeredSubgroup(tbls, refs, inDeg)
	return local, nil
}

// layoutRadial places the highest-degree hub tables in the inner core ring, connected satellites in
// outer concentric rings with guaranteed non-overlapping arc spacing, and orphan tables neatly below.
func layoutRadial(db schema.DatabaseSchema) (map[string]Rect, []SchemaCluster) {
	deg := make(map[string]int, len(db.Tables))
	for _, r := range db.Relations {
		if r.FromTable == r.ToTable {
			continue
		}
		deg[r.FromTable]++
		deg[r.ToTable]++
	}

	var connected, orphans []schema.Table
	for _, t := range db.Tables {
		if deg[t.ID] == 0 {
			orphans = append(orphans, t)
		} else {
			connected = append(connected, t)
		}
	}

	sort.Slice(connected, func(i, j int) bool {
		if deg[connected[i].ID] != deg[connected[j].ID] {
			return deg[connected[i].ID] > deg[connected[j].ID]
		}
		return connected[i].Name < connected[j].Name
	})
	sort.Slice(orphans, func(i, j int) bool { return orphans[i].Name < orphans[j].Name })

	rects := make(map[string]Rect, len(db.Tables))
	maxBottom := 0.0

	if len(connected) == 1 {
		t := connected[0]
		h := CardHeight(len(t.Columns))
		rects[t.ID] = Rect{X: -CardWidth / 2, Y: -h / 2, W: CardWidth, H: h}
		maxBottom = h / 2
	} else if len(connected) > 1 {
		// Split into concentric rings: ring 0 has up to 6 hubs, ring 1 up to 14, ring 2 up to 24, etc.
		ringCaps := []int{6, 14, 24, 36, 52, 72}
		idx := 0
		ringRadius := 0.0
		for ri := 0; idx < len(connected); ri++ {
			capN := 48 + ri*16
			if ri < len(ringCaps) {
				capN = ringCaps[ri]
			}
			end := idx + capN
			if end > len(connected) {
				end = len(connected)
			}
			ringTbls := connected[idx:end]
			idx = end

			maxH := 160.0
			for _, t := range ringTbls {
				if ch := CardHeight(len(t.Columns)); ch > maxH {
					maxH = ch
				}
			}

			// Guarantee zero overlap around the circumference.
			cardDiag := math.Hypot(CardWidth, maxH) + 52.0
			minR := (float64(len(ringTbls)) * cardDiag) / (2 * math.Pi)
			if ri == 0 && len(ringTbls) <= 3 {
				minR = math.Max(minR, 240.0)
			}
			if ringRadius > 0 {
				minR = math.Max(minR, ringRadius+maxH+120.0)
			}
			ringRadius = minR

			angleOffset := -math.Pi / 2
			if ri%2 == 1 {
				angleOffset += math.Pi / float64(len(ringTbls))
			}
			for k, t := range ringTbls {
				ang := angleOffset + (2*math.Pi*float64(k))/float64(len(ringTbls))
				h := CardHeight(len(t.Columns))
				cx := ringRadius * math.Cos(ang)
				cy := ringRadius * math.Sin(ang)
				rects[t.ID] = Rect{X: cx - CardWidth/2, Y: cy - h/2, W: CardWidth, H: h}
				if cy+h/2 > maxBottom {
					maxBottom = cy + h/2
				}
			}
		}
	}

	// Place standalone/orphan tables in a neat shelf below the radial constellation.
	var clusters []SchemaCluster
	if len(orphans) > 0 {
		cols := int(math.Ceil(math.Sqrt(float64(len(orphans)) * 2.0)))
		if cols < 2 {
			cols = 2
		}
		if cols > 6 {
			cols = 6
		}
		startY := maxBottom + 110.0
		if len(connected) == 0 {
			startY = 0
		}
		totalW := float64(minInt(len(orphans), cols))*(CardWidth+CardGapX) - CardGapX
		startX := -totalW / 2
		curX := startX
		curY := startY + ClusterPad + ClusterHeaderH
		rowH := 0.0
		maxX := startX
		for i, t := range orphans {
			if i > 0 && i%cols == 0 {
				curX = startX
				curY += rowH + CardGapY
				rowH = 0
			}
			h := CardHeight(len(t.Columns))
			rects[t.ID] = Rect{X: curX, Y: curY, W: CardWidth, H: h}
			if curX+CardWidth > maxX {
				maxX = curX + CardWidth
			}
			if h > rowH {
				rowH = h
			}
			curX += CardWidth + CardGapX
		}
		clusters = append(clusters, SchemaCluster{
			Name:  "standalone",
			X:     startX - ClusterPad,
			Y:     startY,
			W:     (maxX - startX) + ClusterPad*2,
			H:     (curY + rowH - startY) + ClusterPad,
			Count: len(orphans),
		})
	}

	return rects, clusters
}

// layoutGrid arranges all tables in a crisp, ultra-compact uniform grid (sorted by degree then name).
func layoutGrid(db schema.DatabaseSchema) (map[string]Rect, []SchemaCluster) {
	deg := make(map[string]int, len(db.Tables))
	for _, r := range db.Relations {
		if r.FromTable != r.ToTable {
			deg[r.FromTable]++
			deg[r.ToTable]++
		}
	}
	tbls := append([]schema.Table(nil), db.Tables...)
	sort.Slice(tbls, func(i, j int) bool {
		if deg[tbls[i].ID] != deg[tbls[j].ID] {
			return deg[tbls[i].ID] > deg[tbls[j].ID]
		}
		return tbls[i].Name < tbls[j].Name
	})

	cols := int(math.Ceil(math.Sqrt(float64(len(tbls)) * 1.45)))
	if cols < 2 {
		cols = 2
	}
	if cols > 10 {
		cols = 10
	}

	rects := make(map[string]Rect, len(tbls))
	curX, curY, rowH := 0.0, 0.0, 0.0
	for i, t := range tbls {
		if i > 0 && i%cols == 0 {
			curX = 0
			curY += rowH + CardGapY
			rowH = 0
		}
		h := CardHeight(len(t.Columns))
		rects[t.ID] = Rect{X: curX, Y: curY, W: CardWidth, H: h}
		if h > rowH {
			rowH = h
		}
		curX += CardWidth + CardGapX
	}
	return rects, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
