package storage

import (
	"testing"

	"relate/internal/graph"
)

func TestStoreConnectionsAndLayouts(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	saved, err := st.SaveConnection(ConnectionProfile{
		Name:   "Prod PG",
		Engine: "postgres",
		DSN:    "postgres://reader:supersecret@db.internal:5432/app",
	})
	if err != nil {
		t.Fatalf("SaveConnection: %v", err)
	}
	list := st.ListConnections()
	if len(list) != 1 || list[0].DSN != "" {
		t.Fatalf("expected 1 masked connection, got %+v", list)
	}

	// Re-open store from disk and decrypt DSN via DPAPI.
	st2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reopen NewStore: %v", err)
	}
	got, err := st2.GetConnection(saved.ID)
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}
	if got.DSN != "postgres://reader:supersecret@db.internal:5432/app" {
		t.Fatalf("decrypted DSN mismatch: %q", got.DSN)
	}

	// Layout persistence
	pos := map[string]graph.Vec2{"public.users": {X: 120, Y: 240}}
	if err := st2.SaveLayout("postgres:app", pos); err != nil {
		t.Fatalf("SaveLayout: %v", err)
	}
	loaded := st2.LoadLayout("postgres:app")
	if loaded["public.users"].X != 120 || loaded["public.users"].Y != 240 {
		t.Fatalf("loaded layout mismatch: %+v", loaded)
	}
}
