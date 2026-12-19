package graph

import (
	"math"
	"sort"

	"relate/internal/schema"
)

// Vec2 is a 2D point in world or screen space.
type Vec2 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Rect is an axis-aligned bounding box in world coordinates.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func (r Rect) Contains(p Vec2) bool {
	return p.X >= r.X && p.X <= r.X+r.W && p.Y >= r.Y && p.Y <= r.Y+r.H
}

func (r Rect) Intersects(o Rect) bool {
	return r.X <= o.X+o.W && r.X+r.W >= o.X && r.Y <= o.Y+o.H && r.Y+r.H >= o.Y
}

// Camera manages pan and zoom on the infinite canvas.
type Camera struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}

func (c Camera) ScreenToWorld(sx, sy float64) Vec2 {
	z := c.Zoom
	if z <= 0 {
		z = 1
	}
	return Vec2{X: (sx - c.X) / z, Y: (sy - c.Y) / z}
}

func (c Camera) WorldToScreen(wx, wy float64) Vec2 {
	return Vec2{X: wx*c.Zoom + c.X, Y: wy*c.Zoom + c.Y}
}

// VisibleBounds returns the world-space rectangle currently visible inside a viewport.
func (c Camera) VisibleBounds(viewW, viewH, padWorld float64) Rect {
	tl := c.ScreenToWorld(0, 0)
	br := c.ScreenToWorld(viewW, viewH)
	return Rect{
		X: tl.X - padWorld,
		Y: tl.Y - padWorld,
		W: (br.X - tl.X) + padWorld*2,
		H: (br.Y - tl.Y) + padWorld*2,
	}
}

// LODTier returns "cluster", "compact", or "full" based on camera zoom.
func (c Camera) LODTier() string {
	switch {
	case c.Zoom < 0.35:
		return "cluster"
	case c.Zoom < 0.70:
		return "compact"
	default:
		return "full"
	}
}

// TableCard is a positioned, visible table sent to the Canvas2D frontend.
type TableCard struct {
	Table       schema.Table `json:"table"`
	Rect        Rect         `json:"rect"`
	DiffStatus  string       `json:"diffStatus,omitempty"`
	HealthCount int          `json:"healthCount,omitempty"`
	HealthSev   string       `json:"healthSev,omitempty"`
	InJoinPath  bool         `json:"inJoinPath,omitempty"`
}

// RelationCurve is a column-anchored Cubic Bezier connector between two tables.
type RelationCurve struct {
	Relation   schema.Relation `json:"relation"`
	From       Vec2            `json:"from"`
	To         Vec2            `json:"to"`
	Control    Vec2            `json:"control"`
	Control2   Vec2            `json:"control2"`
	InJoinPath bool            `json:"inJoinPath,omitempty"`
}

// RenderState is the viewport-culled snapshot sent from Go WASM to Canvas2D.
type RenderState struct {
	Camera       Camera                 `json:"camera"`
	LOD          string                 `json:"lod"`
	TotalTables  int                    `json:"totalTables"`
	TotalRels    int                    `json:"totalRelations"`
	Clusters     []SchemaCluster        `json:"clusters"`
	Tables       []TableCard            `json:"tables"`
	Relations    []RelationCurve        `json:"relations"`
	SelectedID   string                 `json:"selectedId,omitempty"`
	HoverID      string                 `json:"hoverId,omitempty"`
	FocusRootID  string                 `json:"focusRootId,omitempty"`
	FocusHops    int                    `json:"focusHops,omitempty"`
	ShowVirtual  bool                   `json:"showVirtual"`
	JoinPath     *schema.JoinPath       `json:"joinPath,omitempty"`
	Health       []schema.HealthFinding `json:"health,omitempty"`
	IsDragging   bool                   `json:"isDragging"`
	Cursor       string                 `json:"cursor"`
	EngineName   string                 `json:"engineName,omitempty"`
	DatabaseName string                 `json:"databaseName,omitempty"`
	LayoutMode   string                 `json:"layoutMode,omitempty"`
}

// Engine holds the interactive ERD state inside Go WASM.
type Engine struct {
	db          schema.DatabaseSchema
	virtualRels []schema.Relation
	rects       map[string]Rect
	tableByID   map[string]schema.Table
	clusters    []SchemaCluster
	savedPos    map[string]Vec2
	diff        *schema.SchemaDiff

	camera      Camera
	viewW       float64
	viewH       float64
	selectedID  string
	hoverID     string
	focusRootID string
	focusHops   int
	focusSet    map[string]bool
	showVirtual bool
	joinPath    *schema.JoinPath
	layoutMode  LayoutMode

	draggingID  string
	dragOffset  Vec2
	panning     bool
	panStart    Vec2
	panCamStart Vec2
	dirty       bool
}

// NewEngine creates an empty graph engine.
func NewEngine() *Engine {
	return &Engine{
		rects:      make(map[string]Rect),
		tableByID:  make(map[string]schema.Table),
		savedPos:   make(map[string]Vec2),
		camera:     Camera{X: 60, Y: 60, Zoom: 0.9},
		viewW:      1280,
		viewH:      800,
		layoutMode: LayoutDomain,
		dirty:      true,
	}
}

// SetViewport updates the screen viewport dimensions in CSS pixels.
func (e *Engine) SetViewport(w, h float64) {
	if w > 0 && h > 0 {
		e.viewW = w
		e.viewH = h
		e.dirty = true
	}
}

// LoadSchema replaces the active schema, runs health & virtual FK analysis, and lays out all tables.
func (e *Engine) LoadSchema(db schema.DatabaseSchema, saved map[string]Vec2) {
	e.db = db
	e.virtualRels = InferVirtualRelations(db)
	e.db.Health = AnalyzeHealth(db)
	if saved != nil {
		e.savedPos = saved
	}
	e.tableByID = make(map[string]schema.Table, len(db.Tables))
	for _, t := range db.Tables {
		e.tableByID[t.ID] = t
	}
	if e.layoutMode == "" {
		e.layoutMode = LayoutDomain
	}
	e.rects, e.clusters = ComputeLayoutMode(db, e.layoutMode, e.savedPos)
	e.focusRootID = ""
	e.focusSet = nil
	e.joinPath = nil
	e.diff = nil
	e.selectedID = ""
	e.FitToView()
	e.dirty = true
}

// SetLayoutMode switches the organization algorithm, clears manual drag offsets, and refits the view.
func (e *Engine) SetLayoutMode(mode string) {
	e.layoutMode = NormalizeLayoutMode(mode)
	e.savedPos = make(map[string]Vec2)
	if len(e.db.Tables) > 0 {
		e.rects, e.clusters = ComputeLayoutMode(e.db, e.layoutMode, nil)
		e.FitToView()
	}
	e.dirty = true
}

// Rearrange recomputes the active layout mode cleanly (resetting any manual card drags).
func (e *Engine) Rearrange() {
	e.SetLayoutMode(string(e.layoutMode))
}

// Clear resets the graph engine to an empty state (used on Disconnect).
func (e *Engine) Clear() {
	e.db = schema.DatabaseSchema{}
	e.virtualRels = nil
	e.rects = make(map[string]Rect)
	e.tableByID = make(map[string]schema.Table)
	e.clusters = nil
	e.savedPos = make(map[string]Vec2)
	e.diff = nil
	e.selectedID = ""
	e.hoverID = ""
	e.focusRootID = ""
	e.focusHops = 0
	e.focusSet = nil
	e.joinPath = nil
	e.camera = Camera{X: 60, Y: 60, Zoom: 0.9}
	e.dirty = true
}

// FitToView frames all active tables (or focused tables) smoothly inside the viewport.
func (e *Engine) FitToView() {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	count := 0
	for id, r := range e.rects {
		if e.focusSet != nil && !e.focusSet[id] {
			continue
		}
		if r.X < minX {
			minX = r.X
		}
		if r.Y < minY {
			minY = r.Y
		}
		if r.X+r.W > maxX {
			maxX = r.X + r.W
		}
		if r.Y+r.H > maxY {
			maxY = r.Y + r.H
		}
		count++
	}
	if count == 0 {
		e.camera = Camera{X: 60, Y: 60, Zoom: 1}
		e.dirty = true
		return
	}
	w := maxX - minX
	h := maxY - minY
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	pad := 80.0
	zx := (e.viewW - pad*2) / w
	zy := (e.viewH - pad*2) / h
	z := math.Min(zx, zy)
	if z > 1.05 {
		z = 1.05
	}
	if z < 0.12 {
		z = 0.12
	}
	cx := minX + w/2
	cy := minY + h/2
	e.camera = Camera{
		X:    e.viewW/2 - cx*z,
		Y:    e.viewH/2 - cy*z,
		Zoom: z,
	}
	e.dirty = true
}

// FocusOnTable centers the camera on a specific table at a readable zoom level.
func (e *Engine) FocusOnTable(id string) bool {
	r, ok := e.rects[id]
	if !ok {
		return false
	}
	z := e.camera.Zoom
	if z < 0.85 {
		z = 0.92
	}
	e.camera = Camera{
		X:    e.viewW/2 - (r.X+r.W/2)*z,
		Y:    e.viewH/2 - (r.Y+r.H/2)*z,
		Zoom: z,
	}
	e.selectedID = id
	e.dirty = true
	return true
}

// SetFocusNeighborhood enables N-hop focus mode around rootID. Pass hops <= 0 or empty rootID to clear.
func (e *Engine) SetFocusNeighborhood(rootID string, hops int) {
	if rootID == "" || hops <= 0 {
		e.focusRootID = ""
		e.focusHops = 0
		e.focusSet = nil
		e.dirty = true
		return
	}
	if _, ok := e.tableByID[rootID]; !ok {
		return
	}
	adj := make(map[string][]string)
	for _, r := range e.allActiveRelations() {
		adj[r.FromTable] = append(adj[r.FromTable], r.ToTable)
		adj[r.ToTable] = append(adj[r.ToTable], r.FromTable)
	}

	set := map[string]bool{rootID: true}
	frontier := []string{rootID}
	for step := 0; step < hops && len(frontier) > 0; step++ {
		var next []string
		for _, cur := range frontier {
			for _, nb := range adj[cur] {
				if !set[nb] {
					set[nb] = true
					next = append(next, nb)
				}
			}
		}
		frontier = next
	}
	e.focusRootID = rootID
	e.focusHops = hops
	e.focusSet = set
	e.FitToView()
	e.dirty = true
}

// SetShowVirtual toggles inferred *_id virtual relations.
func (e *Engine) SetShowVirtual(show bool) {
	e.showVirtual = show
	if e.focusRootID != "" && e.focusHops > 0 {
		e.SetFocusNeighborhood(e.focusRootID, e.focusHops)
	}
	e.dirty = true
}

// ComputeJoinPath finds and highlights the shortest FK join path between two tables.
func (e *Engine) ComputeJoinPath(fromID, toID string) (schema.JoinPath, bool) {
	combined := e.db
	if e.showVirtual {
		combined.Relations = e.allActiveRelations()
	}
	jp, ok := ShortestJoinPath(combined, fromID, toID, e.showVirtual)
	if !ok {
		e.joinPath = nil
		e.dirty = true
		return schema.JoinPath{}, false
	}
	e.joinPath = &jp
	e.dirty = true
	return jp, true
}

// ClearJoinPath clears any highlighted join path.
func (e *Engine) ClearJoinPath() {
	e.joinPath = nil
	e.dirty = true
}

// ApplyDiff applies a SchemaDiff overlay onto the active schema.
func (e *Engine) ApplyDiff(other schema.DatabaseSchema) schema.SchemaDiff {
	d := DiffSchemas(e.db, other)
	e.diff = &d
	e.dirty = true
	return d
}

// ClearDiff clears any active schema diff overlay.
func (e *Engine) ClearDiff() {
	e.diff = nil
	e.dirty = true
}

// SavedPositions returns a copy of user-adjusted table positions for persistence.
func (e *Engine) SavedPositions() map[string]Vec2 {
	out := make(map[string]Vec2, len(e.savedPos))
	for k, v := range e.savedPos {
		out[k] = v
	}
	return out
}

// OnPointerDown handles selection, card dragging, or canvas panning.
func (e *Engine) OnPointerDown(sx, sy float64, buttons int, spaceKey bool) {
	if buttons == 4 || spaceKey {
		e.panning = true
		e.panStart = Vec2{X: sx, Y: sy}
		e.panCamStart = Vec2{X: e.camera.X, Y: e.camera.Y}
		e.dirty = true
		return
	}
	w := e.camera.ScreenToWorld(sx, sy)
	hit := e.hitTestTable(w)
	if hit != "" {
		e.selectedID = hit
		e.draggingID = hit
		r := e.rects[hit]
		e.dragOffset = Vec2{X: w.X - r.X, Y: w.Y - r.Y}
		e.dirty = true
		return
	}
	// Empty canvas drag pans smoothly.
	e.selectedID = ""
	e.panning = true
	e.panStart = Vec2{X: sx, Y: sy}
	e.panCamStart = Vec2{X: e.camera.X, Y: e.camera.Y}
	e.dirty = true
}

// OnPointerMove updates dragging, panning, or hover target.
func (e *Engine) OnPointerMove(sx, sy float64) {
	if e.panning {
		e.camera.X = e.panCamStart.X + (sx - e.panStart.X)
		e.camera.Y = e.panCamStart.Y + (sy - e.panStart.Y)
		e.dirty = true
		return
	}
	w := e.camera.ScreenToWorld(sx, sy)
	if e.draggingID != "" {
		r := e.rects[e.draggingID]
		r.X = w.X - e.dragOffset.X
		r.Y = w.Y - e.dragOffset.Y
		e.rects[e.draggingID] = r
		e.savedPos[e.draggingID] = Vec2{X: r.X, Y: r.Y}
		e.dirty = true
		return
	}
	hit := e.hitTestTable(w)
	if hit != e.hoverID {
		e.hoverID = hit
		e.dirty = true
	}
}

// OnPointerUp finishes dragging or panning.
func (e *Engine) OnPointerUp() {
	if e.panning || e.draggingID != "" {
		e.panning = false
		e.draggingID = ""
		e.dirty = true
	}
}

// OnWheel zooms around the cursor or pans smoothly.
func (e *Engine) OnWheel(deltaX, deltaY float64, ctrlKey bool, sx, sy float64) {
	if ctrlKey || deltaX == 0 {
		factor := math.Exp(-deltaY * 0.0016)
		newZoom := e.camera.Zoom * factor
		if newZoom < 0.08 {
			newZoom = 0.08
		}
		if newZoom > 2.5 {
			newZoom = 2.5
		}
		wBefore := e.camera.ScreenToWorld(sx, sy)
		e.camera.Zoom = newZoom
		e.camera.X = sx - wBefore.X*newZoom
		e.camera.Y = sy - wBefore.Y*newZoom
	} else {
		e.camera.X -= deltaX
		e.camera.Y -= deltaY
	}
	e.dirty = true
}

// IsDirty reports whether RenderState has changed since the last export.
func (e *Engine) IsDirty() bool {
	return e.dirty
}

func (e *Engine) hitTestTable(w Vec2) string {
	for i := len(e.db.Tables) - 1; i >= 0; i-- {
		id := e.db.Tables[i].ID
		if e.focusSet != nil && !e.focusSet[id] {
			continue
		}
		if r, ok := e.rects[id]; ok && r.Contains(w) {
			return id
		}
	}
	return ""
}

func (e *Engine) allActiveRelations() []schema.Relation {
	if !e.showVirtual || len(e.virtualRels) == 0 {
		return e.db.Relations
	}
	out := make([]schema.Relation, 0, len(e.db.Relations)+len(e.virtualRels))
	out = append(out, e.db.Relations...)
	out = append(out, e.virtualRels...)
	return out
}

// GetRenderState returns a viewport-culled snapshot for Canvas2D rendering and clears dirty.
func (e *Engine) GetRenderState() RenderState {
	e.dirty = false
	vis := e.camera.VisibleBounds(e.viewW, e.viewH, 160)

	healthCount := make(map[string]int)
	healthSev := make(map[string]string)
	for _, h := range e.db.Health {
		healthCount[h.TableID]++
		if h.Severity == "warning" || healthSev[h.TableID] == "" {
			healthSev[h.TableID] = h.Severity
		}
	}

	jpTables := make(map[string]bool)
	jpRels := make(map[string]bool)
	if e.joinPath != nil {
		for _, id := range e.joinPath.Tables {
			jpTables[id] = true
		}
		for _, r := range e.joinPath.Relations {
			jpRels[r.ID] = true
		}
	}

	visibleTables := make([]TableCard, 0, 64)
	visibleSet := make(map[string]bool, 64)
	for _, t := range e.db.Tables {
		if e.focusSet != nil && !e.focusSet[t.ID] {
			continue
		}
		r, ok := e.rects[t.ID]
		if !ok || !r.Intersects(vis) {
			continue
		}
		status := ""
		if e.diff != nil {
			status = e.diff.TableStatus[t.ID]
		}
		visibleTables = append(visibleTables, TableCard{
			Table:       t,
			Rect:        r,
			DiffStatus:  status,
			HealthCount: healthCount[t.ID],
			HealthSev:   healthSev[t.ID],
			InJoinPath:  jpTables[t.ID],
		})
		visibleSet[t.ID] = true
	}

	rels := e.allActiveRelations()
	visibleRels := make([]RelationCurve, 0, 128)
	for _, rel := range rels {
		if e.focusSet != nil && (!e.focusSet[rel.FromTable] || !e.focusSet[rel.ToTable]) {
			continue
		}
		if !visibleSet[rel.FromTable] && !visibleSet[rel.ToTable] {
			continue
		}
		fr, ok1 := e.rects[rel.FromTable]
		tr, ok2 := e.rects[rel.ToTable]
		if !ok1 || !ok2 {
			continue
		}
		ft := e.tableByID[rel.FromTable]
		tt := e.tableByID[rel.ToTable]
		visibleRels = append(visibleRels, buildCurve(rel, fr, ft, tr, tt, jpRels[rel.ID]))
	}

	// Filter clusters to visible viewport
	visClusters := make([]SchemaCluster, 0, len(e.clusters))
	if e.focusSet == nil {
		for _, cl := range e.clusters {
			cr := Rect{X: cl.X, Y: cl.Y, W: cl.W, H: cl.H}
			if cr.Intersects(vis) {
				visClusters = append(visClusters, cl)
			}
		}
	}

	cursor := "default"
	if e.panning {
		cursor = "grabbing"
	} else if e.draggingID != "" {
		cursor = "grabbing"
	} else if e.hoverID != "" {
		cursor = "pointer"
	}

	return RenderState{
		Camera:       e.camera,
		LOD:          e.camera.LODTier(),
		TotalTables:  len(e.db.Tables),
		TotalRels:    len(rels),
		Clusters:     visClusters,
		Tables:       visibleTables,
		Relations:    visibleRels,
		SelectedID:   e.selectedID,
		HoverID:      e.hoverID,
		FocusRootID:  e.focusRootID,
		FocusHops:    e.focusHops,
		ShowVirtual:  e.showVirtual,
		JoinPath:     e.joinPath,
		Health:       e.db.Health,
		IsDragging:   e.draggingID != "" || e.panning,
		Cursor:       cursor,
		EngineName:   e.db.Engine,
		DatabaseName: e.db.Name,
		LayoutMode:   string(e.layoutMode),
	}
}

func buildCurve(rel schema.Relation, fr Rect, ft schema.Table, tr Rect, tt schema.Table, inJP bool) RelationCurve {
	fy := ColumnAnchorY(fr.Y, ft, rel.FromCol)
	ty := ColumnAnchorY(tr.Y, tt, rel.ToCol)

	fromCenter := fr.X + fr.W/2
	toCenter := tr.X + tr.W/2
	dx := toCenter - fromCenter

	// Same-column vertical relation: route cleanly along the outer right gutter (C-curve)
	// so the connector never slices behind or across table cards.
	if math.Abs(dx) < CardWidth*0.75 {
		rightX := math.Max(fr.X+fr.W, tr.X+tr.W) + 2
		p0 := Vec2{X: fr.X + fr.W + 2, Y: fy}
		p3 := Vec2{X: tr.X + tr.W + 2, Y: ty}
		arc := math.Abs(ty-fy) * 0.32
		if arc < 44 {
			arc = 44
		}
		if arc > 110 {
			arc = 110
		}
		return RelationCurve{
			Relation:   rel,
			From:       p0,
			To:         p3,
			Control:    Vec2{X: rightX + arc, Y: fy},
			Control2:   Vec2{X: rightX + arc, Y: ty},
			InJoinPath: inJP,
		}
	}

	var p0, p3 Vec2
	var dirFrom, dirTo float64
	if dx > 0 {
		p0 = Vec2{X: fr.X + fr.W + 2, Y: fy}
		p3 = Vec2{X: tr.X - 2, Y: ty}
		dirFrom = 1
		dirTo = -1
	} else {
		p0 = Vec2{X: fr.X - 2, Y: fy}
		p3 = Vec2{X: tr.X + tr.W + 2, Y: ty}
		dirFrom = -1
		dirTo = 1
	}

	span := math.Abs(p3.X - p0.X)
	off := span * 0.44
	if off < 34 {
		off = 34
	}
	if off > 150 {
		off = 150
	}

	return RelationCurve{
		Relation:   rel,
		From:       p0,
		To:         p3,
		Control:    Vec2{X: p0.X + dirFrom*off, Y: p0.Y},
		Control2:   Vec2{X: p3.X + dirTo*off, Y: p3.Y},
		InJoinPath: inJP,
	}
}

// SearchTables returns sorted table/column matches for Command Palette jump.
func (e *Engine) SearchTables() []TableSummary {
	out := make([]TableSummary, 0, len(e.db.Tables))
	for _, t := range e.db.Tables {
		cols := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			cols[i] = c.Name
		}
		out = append(out, TableSummary{
			ID:          t.ID,
			Schema:      t.Schema,
			Name:        t.Name,
			RowEstimate: t.RowEstimate,
			Columns:     cols,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// TableSummary is a compact entry for Command Palette fuzzy search.
type TableSummary struct {
	ID          string   `json:"id"`
	Schema      string   `json:"schema"`
	Name        string   `json:"name"`
	RowEstimate int64    `json:"rowEstimate"`
	Columns     []string `json:"columns"`
}
