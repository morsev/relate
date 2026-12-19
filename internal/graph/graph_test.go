package graph

import (
	"fmt"
	"strings"
	"testing"

	"relate/internal/ddl"
	"relate/internal/schema"
)

func sampleSchema(t *testing.T) schema.DatabaseSchema {
	t.Helper()
	sql := `
	CREATE TABLE public.organizations (
		id UUID PRIMARY KEY,
		name TEXT NOT NULL
	);
	CREATE TABLE public.users (
		id UUID PRIMARY KEY,
		organization_id UUID NOT NULL REFERENCES public.organizations(id),
		email TEXT NOT NULL UNIQUE
	);
	CREATE TABLE public.orders (
		id BIGSERIAL PRIMARY KEY,
		user_id UUID NOT NULL REFERENCES public.users(id),
		total_cents INT NOT NULL
	);
	CREATE TABLE public.invoices (
		id BIGSERIAL PRIMARY KEY,
		order_id BIGINT NOT NULL,
		paid BOOLEAN NOT NULL
	);
	CREATE TABLE public.audit_logs (
		message TEXT NOT NULL
	);
	CREATE INDEX idx_orders_user ON public.orders (user_id);
	`
	db, err := ddl.ParseSQL(sql, "sample")
	if err != nil {
		t.Fatalf("ParseSQL: %v", err)
	}
	return db
}

func TestVirtualRelationsHealthAndJoinPath(t *testing.T) {
	db := sampleSchema(t)

	// Virtual FK inference should find invoices.order_id -> orders.id
	vrels := InferVirtualRelations(db)
	foundVirtual := false
	for _, r := range vrels {
		if r.FromTable == "public.invoices" && r.FromCol == "order_id" && r.ToTable == "public.orders" && r.Virtual {
			foundVirtual = true
		}
	}
	if !foundVirtual {
		t.Fatalf("expected virtual relation invoices.order_id -> orders.id, got %+v", vrels)
	}

	// Health X-Ray: users.organization_id has no index; audit_logs has no PK & is orphan
	findings := AnalyzeHealth(db)
	var hasNoIdx, hasNoPK, hasOrphan bool
	for _, f := range findings {
		if f.TableID == "public.users" && f.Kind == "fk_no_index" && f.Column == "organization_id" {
			hasNoIdx = true
		}
		if f.TableID == "public.audit_logs" && f.Kind == "no_pk" {
			hasNoPK = true
		}
		if f.TableID == "public.audit_logs" && f.Kind == "orphan" {
			hasOrphan = true
		}
	}
	if !hasNoIdx || !hasNoPK || !hasOrphan {
		t.Fatalf("missing expected health findings (noIdx=%v noPK=%v orphan=%v): %+v", hasNoIdx, hasNoPK, hasOrphan, findings)
	}

	// Shortest Join Path: organizations -> invoices (with virtual relations enabled)
	eng := NewEngine()
	eng.LoadSchema(db, nil)
	eng.SetShowVirtual(true)
	jp, ok := eng.ComputeJoinPath("public.organizations", "public.invoices")
	if !ok {
		t.Fatal("expected shortest join path from organizations to invoices")
	}
	if len(jp.Tables) != 4 {
		t.Fatalf("expected 4 tables in join path, got %v", jp.Tables)
	}
	if !strings.Contains(jp.SQL, "JOIN public.invoices") {
		t.Fatalf("unexpected generated SQL:\n%s", jp.SQL)
	}

	// N-Hop Focus Mode: 1 hop around users should include organizations, users, orders
	eng.SetFocusNeighborhood("public.users", 1)
	st := eng.GetRenderState()
	if len(st.Tables) != 3 {
		t.Fatalf("expected 3 tables in 1-hop focus around users, got %d", len(st.Tables))
	}
}

func TestSchemaDiff(t *testing.T) {
	base := sampleSchema(t)
	targetSQL := `
	CREATE TABLE public.organizations (
		id UUID PRIMARY KEY,
		name TEXT NOT NULL,
		plan TEXT NOT NULL
	);
	CREATE TABLE public.users (
		id UUID PRIMARY KEY,
		organization_id UUID NOT NULL REFERENCES public.organizations(id),
		email VARCHAR(320) NOT NULL UNIQUE
	);
	CREATE TABLE public.payments (
		id BIGSERIAL PRIMARY KEY,
		amount INT NOT NULL
	);
	`
	target, _ := ddl.ParseSQL(targetSQL, "target")
	diff := DiffSchemas(base, target)
	if diff.TableStatus["public.payments"] != "added" {
		t.Fatalf("expected payments added, got %+v", diff.TableStatus)
	}
	if diff.TableStatus["public.orders"] != "removed" {
		t.Fatalf("expected orders removed, got %+v", diff.TableStatus)
	}
	if diff.TableStatus["public.organizations"] != "modified" {
		t.Fatalf("expected organizations modified, got %+v", diff.TableStatus)
	}
}

func syntheticSchema(numTables int) schema.DatabaseSchema {
	db := schema.DatabaseSchema{
		Engine: "postgres",
		Name:   "large",
		Tables: make([]schema.Table, numTables),
	}
	schemas := []string{"core", "billing", "auth", "analytics", "inventory"}
	db.Schemas = schemas
	for i := 0; i < numTables; i++ {
		sc := schemas[i%len(schemas)]
		name := fmt.Sprintf("tbl_%04d", i)
		id := schema.TableID(sc, name)
		cols := []schema.Column{
			{Name: "id", Type: "bigint", IsPK: true},
			{Name: "name", Type: "text"},
			{Name: "created_at", Type: "timestamptz"},
		}
		if i > 0 {
			parentSc := schemas[(i-1)%len(schemas)]
			parentID := schema.TableID(parentSc, fmt.Sprintf("tbl_%04d", i-1))
			cols = append(cols, schema.Column{Name: "parent_id", Type: "bigint", IsFK: true})
			db.Relations = append(db.Relations, schema.Relation{
				ID:          fmt.Sprintf("fk_%d", i),
				FromTable:   id,
				FromCol:     "parent_id",
				ToTable:     parentID,
				ToCol:       "id",
				Cardinality: "1:N",
			})
		}
		db.Tables[i] = schema.Table{ID: id, Schema: sc, Name: name, Columns: cols}
	}
	return db
}

func BenchmarkLayout1000Tables(b *testing.B) {
	db := syntheticSchema(1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ComputeLayout(db, nil)
	}
}

func BenchmarkViewportCull2000(b *testing.B) {
	db := syntheticSchema(2000)
	eng := NewEngine()
	eng.SetViewport(1440, 900)
	eng.LoadSchema(db, nil)
	eng.camera.Zoom = 0.85
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		eng.GetRenderState()
	}
}
