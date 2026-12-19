package ddl

import (
	"testing"
)

func TestParseSQL(t *testing.T) {
	sql := `
	-- Core e-commerce schema
	CREATE TABLE auth.users (
		id UUID PRIMARY KEY,
		email VARCHAR(255) NOT NULL UNIQUE,
		password_hash TEXT NOT NULL,
		created_at TIMESTAMP WITH TIME ZONE NOT NULL
	);

	CREATE TABLE public.orders (
		id BIGSERIAL PRIMARY KEY,
		user_id UUID NOT NULL REFERENCES auth.users(id),
		total_cents INT NOT NULL,
		coupon_id INT
	);

	CREATE TABLE public.order_items (
		id BIGSERIAL PRIMARY KEY,
		order_id BIGINT NOT NULL,
		sku TEXT NOT NULL,
		qty INT NOT NULL,
		CONSTRAINT fk_items_order FOREIGN KEY (order_id) REFERENCES public.orders(id)
	);

	CREATE INDEX idx_orders_user ON public.orders (user_id);
	`

	db, err := ParseSQL(sql, "ecommerce.sql")
	if err != nil {
		t.Fatalf("ParseSQL failed: %v", err)
	}
	if len(db.Tables) != 3 {
		t.Fatalf("expected 3 tables, got %d", len(db.Tables))
	}
	if len(db.Schemas) != 2 {
		t.Fatalf("expected 2 schemas (auth, public), got %v", db.Schemas)
	}
	if len(db.Relations) != 2 {
		t.Fatalf("expected 2 FKs, got %d: %+v", len(db.Relations), db.Relations)
	}
	orders := db.Tables[1]
	if len(orders.Indexes) != 1 || orders.Indexes[0].Name != "idx_orders_user" {
		t.Fatalf("expected idx_orders_user on orders, got %+v", orders.Indexes)
	}
}
