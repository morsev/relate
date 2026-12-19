package render

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"relate/internal/graph"
	"relate/internal/schema"
	webassets "relate/web"
)

// Options configures headless HiDPI PNG export of a DatabaseSchema.
type Options struct {
	Scale    float64
	Padding  float64
	ShowGrid bool
}

var (
	fontOnce   sync.Once
	parsedFont *opentype.Font
)

func faceForSize(sizePx float64) font.Face {
	fontOnce.Do(func() {
		if data, err := fs.ReadFile(webassets.FS, "fonts/JetBrainsMono-Regular.ttf"); err == nil {
			parsedFont, _ = opentype.Parse(data)
		}
	})
	if parsedFont != nil {
		if f, err := opentype.NewFace(parsedFont, &opentype.FaceOptions{Size: sizePx, DPI: 72, Hinting: font.HintingFull}); err == nil {
			return f
		}
	}
	return basicfont.Face7x13
}

// RenderSchemaToPNG renders a DatabaseSchema using Relate's dark minimalist palette and Cubic Bezier FKs.
func RenderSchemaToPNG(db schema.DatabaseSchema, opts Options) ([]byte, error) {
	if opts.Scale <= 0 {
		opts.Scale = 2.0
	}
	if opts.Padding <= 0 {
		opts.Padding = 64
	}

	rects, clusters := graph.ComputeLayout(db, nil)
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, r := range rects {
		minX = math.Min(minX, r.X)
		minY = math.Min(minY, r.Y)
		maxX = math.Max(maxX, r.X+r.W)
		maxY = math.Max(maxY, r.Y+r.H)
	}
	for _, cl := range clusters {
		minX = math.Min(minX, cl.X)
		minY = math.Min(minY, cl.Y)
		maxX = math.Max(maxX, cl.X+cl.W)
		maxY = math.Max(maxY, cl.Y+cl.H)
	}
	if math.IsInf(minX, 1) {
		minX, minY, maxX, maxY = 0, 0, 640, 360
	}

	minX -= opts.Padding
	minY -= opts.Padding
	worldW := (maxX - minX) + opts.Padding
	worldH := (maxY - minY) + opts.Padding
	scale := opts.Scale
	const maxDim = 6000.0
	if worldW*scale > maxDim {
		scale = maxDim / worldW
	}
	if worldH*scale > maxDim {
		scale = math.Min(scale, maxDim/worldH)
	}

	imgW := max(1, int(math.Ceil(worldW*scale)))
	imgH := max(1, int(math.Ceil(worldH*scale)))
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))

	bg := color.RGBA{0x0A, 0x0A, 0x0A, 0xFF}
	for y := 0; y < imgH; y++ {
		off := img.PixOffset(0, y)
		for x := 0; x < imgW; x++ {
			img.Pix[off+0], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3] = bg.R, bg.G, bg.B, bg.A
			off += 4
		}
	}

	toX := func(wx float64) float64 { return (wx - minX) * scale }
	toY := func(wy float64) float64 { return (wy - minY) * scale }

	if opts.ShowGrid {
		dot := color.RGBA{0xFF, 0xFF, 0xFF, 0x10}
		for wy := math.Floor(minY/28) * 28; wy <= maxY+opts.Padding; wy += 28 {
			py := int(math.Round(toY(wy)))
			for wx := math.Floor(minX/28) * 28; wx <= maxX+opts.Padding; wx += 28 {
				blendPixel(img, int(math.Round(toX(wx))), py, dot, 1.0)
			}
		}
	}

	tableByID := make(map[string]schema.Table, len(db.Tables))
	for _, t := range db.Tables {
		tableByID[t.ID] = t
	}

	// 1. Relation Bezier curves
	fkCol := color.RGBA{0x6B, 0x9A, 0xC4, 0xDD}
	for _, rel := range db.Relations {
		fr, ok1 := rects[rel.FromTable]
		tr, ok2 := rects[rel.ToTable]
		if !ok1 || !ok2 {
			continue
		}
		fy := graph.ColumnAnchorY(fr.Y, tableByID[rel.FromTable], rel.FromCol)
		ty := graph.ColumnAnchorY(tr.Y, tableByID[rel.ToTable], rel.ToCol)
		dx := (tr.X + tr.W/2) - (fr.X + fr.W/2)
		var p0, p1, p2, p3 graph.Vec2
		if math.Abs(dx) < graph.CardWidth*0.75 {
			rightX := math.Max(fr.X+fr.W, tr.X+tr.W) + 2
			arc := math.Max(44, math.Min(110, math.Abs(ty-fy)*0.32))
			p0 = graph.Vec2{X: toX(fr.X + fr.W + 2), Y: toY(fy)}
			p3 = graph.Vec2{X: toX(tr.X + tr.W + 2), Y: toY(ty)}
			p1 = graph.Vec2{X: toX(rightX + arc), Y: toY(fy)}
			p2 = graph.Vec2{X: toX(rightX + arc), Y: toY(ty)}
		} else {
			p0 = graph.Vec2{X: toX(fr.X + fr.W + 2), Y: toY(fy)}
			p3 = graph.Vec2{X: toX(tr.X - 2), Y: toY(ty)}
			dir := 1.0
			if dx < 0 {
				p0.X = toX(fr.X - 2)
				p3.X = toX(tr.X + tr.W + 2)
				dir = -1.0
			}
			off := math.Max(34*scale, math.Min(150*scale, math.Abs(p3.X-p0.X)*0.44))
			p1 = graph.Vec2{X: p0.X + dir*off, Y: p0.Y}
			p2 = graph.Vec2{X: p3.X - dir*off, Y: p3.Y}
		}

		prev := p0
		for i := 1; i <= 40; i++ {
			t := float64(i) / 40.0
			u := 1 - t
			cur := graph.Vec2{
				X: u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X,
				Y: u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y,
			}
			drawSegAA(img, prev, cur, 0.9*scale, fkCol)
			prev = cur
		}
	}

	// 2. Table cards
	headFace := faceForSize(13 * scale)
	colFace := faceForSize(11 * scale)
	typeFace := faceForSize(10 * scale)
	if c, ok := headFace.(interface{ Close() error }); ok {
		defer c.Close()
	}
	if c, ok := colFace.(interface{ Close() error }); ok {
		defer c.Close()
	}
	if c, ok := typeFace.(interface{ Close() error }); ok {
		defer c.Close()
	}

	cardFill := color.RGBA{0x12, 0x12, 0x12, 0xFF}
	cardBorder := color.RGBA{0x2C, 0x2C, 0x2C, 0xFF}
	ink := color.RGBA{0xE2, 0xE2, 0xE2, 0xFF}
	amber := color.RGBA{0xD4, 0x9A, 0x6A, 0xFF}
	slate := color.RGBA{0x6B, 0x9A, 0xC4, 0xFF}
	muted := color.RGBA{0x7A, 0x7A, 0x7A, 0xFF}

	for _, t := range db.Tables {
		r, ok := rects[t.ID]
		if !ok {
			continue
		}
		drawRoundedRect(img, toX(r.X), toY(r.Y), r.W*scale, r.H*scale, 10*scale, 1.2*scale, cardFill, cardBorder)
		drawText(img, headFace, ink, toX(r.X+12), toY(r.Y+24), t.Name)

		for i, col := range t.Columns {
			if i >= graph.MaxVisibleCols {
				drawText(img, typeFace, muted, toX(r.X+12), toY(r.Y+graph.CardHeaderH+float64(i)*graph.CardRowH+15), fmt.Sprintf("+%d more", len(t.Columns)-graph.MaxVisibleCols))
				break
			}
			cy := toY(r.Y + graph.CardHeaderH + float64(i)*graph.CardRowH + 15)
			nc := ink
			if col.IsPK {
				nc = amber
				drawText(img, typeFace, amber, toX(r.X+10), cy, "PK")
			} else if col.IsFK {
				nc = slate
				drawText(img, typeFace, slate, toX(r.X+10), cy, "FK")
			}
			drawText(img, colFace, nc, toX(r.X+32), cy, col.Name)
			drawTextRight(img, typeFace, muted, toX(r.X+r.W-10), cy, col.Type)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawText(img *image.RGBA, face font.Face, col color.RGBA, x, y float64, s string) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(col), Face: face, Dot: fixed.P(int(math.Round(x)), int(math.Round(y)))}
	d.DrawString(s)
}

func drawTextRight(img *image.RGBA, face font.Face, col color.RGBA, rightX, y float64, s string) {
	d := &font.Drawer{Dst: img, Src: image.NewUniform(col), Face: face}
	adv := float64(d.MeasureString(s)) / 64.0
	d.Dot = fixed.P(int(math.Round(rightX-adv)), int(math.Round(y)))
	d.DrawString(s)
}

func drawRoundedRect(img *image.RGBA, x, y, w, h, rad, sw float64, fill, stroke color.RGBA) {
	cx, cy := x+w/2, y+h/2
	hw, hh := w/2-rad, h/2-rad
	hsw := sw / 2
	for py := int(math.Floor(y - sw - 1)); py <= int(math.Ceil(y+h+sw+1)); py++ {
		for px := int(math.Floor(x - sw - 1)); px <= int(math.Ceil(x+w+sw+1)); px++ {
			qx := math.Abs(float64(px)+0.5-cx) - hw
			qy := math.Abs(float64(py)+0.5-cy) - hh
			d := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - rad
			if d < 0.75 {
				blendPixel(img, px, py, fill, clamp01(0.5-d))
			}
			bd := math.Abs(d) - hsw
			if bd < 0.85 {
				blendPixel(img, px, py, stroke, clamp01(0.65-bd))
			}
		}
	}
}

func drawSegAA(img *image.RGBA, a, b graph.Vec2, radius float64, col color.RGBA) {
	minX := int(math.Floor(math.Min(a.X, b.X) - radius - 1))
	maxX := int(math.Ceil(math.Max(a.X, b.X) + radius + 1))
	minY := int(math.Floor(math.Min(a.Y, b.Y) - radius - 1))
	maxY := int(math.Ceil(math.Max(a.Y, b.Y) + radius + 1))
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	for py := minY; py <= maxY; py++ {
		for px := minX; px <= maxX; px++ {
			t := 0.0
			if l2 > 1e-6 {
				t = clamp01(((float64(px)+0.5-a.X)*dx + (float64(py)+0.5-a.Y)*dy) / l2)
			}
			dist := math.Hypot(float64(px)+0.5-(a.X+t*dx), float64(py)+0.5-(a.Y+t*dy))
			if dist < radius+0.85 {
				blendPixel(img, px, py, col, clamp01(radius+0.65-dist))
			}
		}
	}
}

func blendPixel(img *image.RGBA, x, y int, c color.RGBA, cov float64) {
	if cov <= 0 || !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	a := (float64(c.A) / 255.0) * cov
	off := img.PixOffset(x, y)
	inv := 1.0 - a
	img.Pix[off+0] = uint8(float64(c.R)*a + float64(img.Pix[off+0])*inv)
	img.Pix[off+1] = uint8(float64(c.G)*a + float64(img.Pix[off+1])*inv)
	img.Pix[off+2] = uint8(float64(c.B)*a + float64(img.Pix[off+2])*inv)
	img.Pix[off+3] = 0xFF
}

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
