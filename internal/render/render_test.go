package render

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"relate/internal/ddl"
)

func TestRenderPNGAndMermaid(t *testing.T) {
	sql := `
	CREATE TABLE public.users (id UUID PRIMARY KEY, email TEXT NOT NULL UNIQUE);
	CREATE TABLE public.orders (id BIGSERIAL PRIMARY KEY, user_id UUID NOT NULL REFERENCES public.users(id), total INT NOT NULL);
	`
	db, err := ddl.ParseSQL(sql, "shop.sql")
	if err != nil {
		t.Fatalf("ParseSQL: %v", err)
	}

	mmd := RenderMermaidERD(db)
	if !strings.Contains(mmd, "erDiagram") || !strings.Contains(mmd, "orders }o--|| users") {
		t.Fatalf("unexpected mermaid output:\n%s", mmd)
	}

	pngBytes, err := RenderSchemaToPNG(db, Options{Scale: 2, Padding: 48, ShowGrid: true})
	if err != nil {
		t.Fatalf("RenderSchemaToPNG: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("invalid PNG: %v", err)
	}
	if img.Bounds().Dx() < 400 || img.Bounds().Dy() < 150 {
		t.Fatalf("unexpected PNG dimensions: %v", img.Bounds())
	}
}
