package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	_ "modernc.org/sqlite"

	"relate/internal/db"
	"relate/internal/ddl"
	"relate/internal/graph"
	"relate/internal/schema"
	"relate/internal/storage"
)

// Server handles Relate's local REST API for live database introspection and data previews.
type Server struct {
	mu           sync.Mutex
	store        *storage.Store
	activeDriver db.Introspector
	activeSchema schema.DatabaseSchema
	activeKey    string
	demoPath     string
}

// NewServer creates an API server backed by store.
func NewServer(store *storage.Store) *Server {
	return &Server{store: store}
}

// Close closes any active database connection and temporary demo database.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeDriver != nil {
		_ = s.activeDriver.Close()
		s.activeDriver = nil
	}
	if s.demoPath != "" {
		_ = os.Remove(s.demoPath)
		s.demoPath = ""
	}
}

// ServeHTTP dispatches /api/* endpoints. Returns true if handled.
func (s *Server) ServeAPI(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") {
		return false
	}
	switch {
	case p == "/api/connections":
		s.handleConnections(w, r)
	case strings.HasPrefix(p, "/api/connections/"):
		s.handleConnectionByID(w, r, strings.TrimPrefix(p, "/api/connections/"))
	case p == "/api/connect":
		s.handleConnect(w, r)
	case p == "/api/disconnect":
		s.handleDisconnect(w, r)
	case p == "/api/demo":
		s.handleDemo(w, r)
	case p == "/api/rows":
		s.handleRows(w, r)
	case p == "/api/follow-fk":
		s.handleFollowFK(w, r)
	case p == "/api/lineage":
		s.handleLineage(w, r)
	case p == "/api/layout":
		s.handleLayout(w, r)
	case p == "/api/diff":
		s.handleDiff(w, r)
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
	return true
}

func (s *Server) handleConnections(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, s.store.ListConnections())
	case http.MethodPost:
		var prof storage.ConnectionProfile
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&prof); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		saved, err := s.store.SaveConnection(prof)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusCreated, saved)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleConnectionByID(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.store.DeleteConnection(id); err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ProfileID string        `json:"profileId"`
		Engine    string        `json:"engine"`
		DSN       string        `json:"dsn"`
		Schemas   []string      `json:"schemas"`
		SSH       *db.SSHConfig `json:"ssh"`
		SaveName  string        `json:"saveName"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.ProfileID != "" {
		prof, err := s.store.GetConnection(req.ProfileID)
		if err != nil {
			writeErr(w, http.StatusNotFound, err)
			return
		}
		req.Engine = prof.Engine
		req.DSN = prof.DSN
		req.SSH = prof.SSH
	}
	if strings.TrimSpace(req.DSN) == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("dsn is required"))
		return
	}
	drv, err := db.Open(r.Context(), req.Engine, req.DSN, db.ConnectOpts{SSH: req.SSH})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sc, err := drv.Introspect(r.Context(), req.Schemas)
	if err != nil {
		_ = drv.Close()
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sc.Health = graph.AnalyzeHealth(sc)

	if strings.TrimSpace(req.SaveName) != "" {
		_, _ = s.store.SaveConnection(storage.ConnectionProfile{
			Name:   req.SaveName,
			Engine: drv.Engine(),
			DSN:    req.DSN,
			SSH:    req.SSH,
		})
	}

	key := drv.Engine() + ":" + sc.Name
	s.mu.Lock()
	if s.activeDriver != nil {
		_ = s.activeDriver.Close()
	}
	s.activeDriver = drv
	s.activeSchema = sc
	s.activeKey = key
	s.mu.Unlock()

	layout := s.store.LoadLayout(key)
	writeJSON(w, http.StatusOK, map[string]any{
		"schema": sc,
		"layout": layout,
		"dbKey":  key,
	})
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.activeDriver != nil {
		_ = s.activeDriver.Close()
		s.activeDriver = nil
	}
	s.activeSchema = schema.DatabaseSchema{}
	s.activeKey = ""
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDemo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	demoPath, err := ensureDemoSQLite()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	drv, err := db.Open(r.Context(), "sqlite", demoPath, db.ConnectOpts{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sc, err := drv.Introspect(r.Context(), nil)
	if err != nil {
		_ = drv.Close()
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sc.Name = "demo-saas.db"
	sc.Health = graph.AnalyzeHealth(sc)

	key := "sqlite:demo-saas.db"
	s.mu.Lock()
	if s.activeDriver != nil {
		_ = s.activeDriver.Close()
	}
	if s.demoPath != "" && s.demoPath != demoPath {
		_ = os.Remove(s.demoPath)
	}
	s.activeDriver = drv
	s.activeSchema = sc
	s.activeKey = key
	s.demoPath = demoPath
	s.mu.Unlock()

	layout := s.store.LoadLayout(key)
	writeJSON(w, http.StatusOK, map[string]any{
		"schema": sc,
		"layout": layout,
		"dbKey":  key,
	})
}

func (s *Server) handleRows(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req db.RowQuery
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	drv := s.activeDriver
	s.mu.Unlock()
	if drv == nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no live database connected"))
		return
	}
	page, err := drv.PreviewRows(r.Context(), req)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleFollowFK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		TableID string `json:"tableId"`
		Col     string `json:"col"`
		Val     any    `json:"val"`
		MaskPII bool   `json:"maskPii"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	drv := s.activeDriver
	s.mu.Unlock()
	if drv == nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no live database connected"))
		return
	}
	page, err := drv.FollowFK(r.Context(), req.TableID, req.Col, req.Val, req.MaskPII)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleLineage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		TableID string `json:"tableId"`
		PKCol   string `json:"pkCol"`
		PKVal   any    `json:"pkVal"`
		MaskPII bool   `json:"maskPii"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	drv := s.activeDriver
	sc := s.activeSchema
	s.mu.Unlock()
	if drv == nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("no live database connected"))
		return
	}
	lg, err := drv.RecordLineage(r.Context(), sc, req.TableID, req.PKCol, req.PKVal, req.MaskPII)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, lg)
}

func (s *Server) handleLayout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		DBKey     string                `json:"dbKey"`
		Positions map[string]graph.Vec2 `json:"positions"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	key := req.DBKey
	if key == "" {
		s.mu.Lock()
		key = s.activeKey
		s.mu.Unlock()
	}
	if key == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.store.SaveLayout(key, req.Positions); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		SQL    string `json:"sql"`
		Engine string `json:"engine"`
		DSN    string `json:"dsn"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	base := s.activeSchema
	s.mu.Unlock()

	var target schema.DatabaseSchema
	var err error
	if strings.TrimSpace(req.SQL) != "" {
		target, err = ddl.ParseSQL(req.SQL, "target.sql")
	} else if strings.TrimSpace(req.DSN) != "" {
		drv, oerr := db.Open(r.Context(), req.Engine, req.DSN, db.ConnectOpts{})
		if oerr != nil {
			writeErr(w, http.StatusBadRequest, oerr)
			return
		}
		defer drv.Close()
		target, err = drv.Introspect(r.Context(), nil)
	} else {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("sql or dsn is required"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, graph.DiffSchemas(base, target))
}

func ensureDemoSQLite() (string, error) {
	f, err := os.CreateTemp("", "relate-demo-*.db")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	_ = f.Close()
	conn, err := sql.Open("sqlite", tmp)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	stmts := []string{
		`PRAGMA foreign_keys = ON;`,
		`CREATE TABLE organizations (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			plan TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE users (
			id INTEGER PRIMARY KEY,
			organization_id INTEGER NOT NULL REFERENCES organizations(id),
			email TEXT NOT NULL UNIQUE,
			full_name TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			api_token TEXT NOT NULL,
			role TEXT NOT NULL
		);`,
		`CREATE TABLE projects (
			id INTEGER PRIMARY KEY,
			organization_id INTEGER NOT NULL REFERENCES organizations(id),
			owner_id INTEGER NOT NULL REFERENCES users(id),
			slug TEXT NOT NULL UNIQUE,
			status TEXT NOT NULL
		);`,
		`CREATE TABLE orders (
			id INTEGER PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id),
			project_id INTEGER NOT NULL REFERENCES projects(id),
			total_cents INTEGER NOT NULL,
			status TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE order_items (
			id INTEGER PRIMARY KEY,
			order_id INTEGER NOT NULL REFERENCES orders(id),
			sku TEXT NOT NULL,
			qty INTEGER NOT NULL,
			unit_cents INTEGER NOT NULL
		);`,
		`CREATE TABLE invoices (
			id INTEGER PRIMARY KEY,
			order_id INTEGER NOT NULL,
			amount_cents INTEGER NOT NULL,
			paid_at TEXT
		);`,
		`CREATE TABLE audit_events (
			actor_email TEXT NOT NULL,
			action TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE INDEX idx_orders_user ON orders(user_id);`,
		`CREATE INDEX idx_items_order ON order_items(order_id);`,
		`INSERT INTO organizations VALUES
			(1, 'Linearity Labs', 'enterprise', '2025-01-12'),
			(2, 'Northstar AI', 'pro', '2025-03-04'),
			(3, 'Kestrel Cloud', 'starter', '2025-06-19');`,
		`INSERT INTO users VALUES
			(10, 1, 'alice@linearity.dev', 'Alice Martins', '$2a$12$x8f1a9c0', 'tok_live_99a1b2', 'admin'),
			(11, 1, 'bruno@linearity.dev', 'Bruno Costa', '$2a$12$k2d9e4b1', 'tok_live_44c8d9', 'engineer'),
			(12, 2, 'carla@northstar.ai', 'Carla Lima', '$2a$12$m7p3q1z8', 'tok_live_71f0e3', 'admin'),
			(13, 3, 'diego@kestrel.io', 'Diego Souza', '$2a$12$r4t6y8u2', 'tok_live_18a5c7', 'owner');`,
		`INSERT INTO projects VALUES
			(100, 1, 10, 'core-api', 'active'),
			(101, 1, 11, 'billing-v2', 'active'),
			(102, 2, 12, 'inference-grid', 'active'),
			(103, 3, 13, 'edge-cache', 'paused');`,
		`INSERT INTO orders VALUES
			(1000, 10, 100, 29900, 'paid', '2026-11-01'),
			(1001, 10, 101, 49900, 'paid', '2026-11-15'),
			(1002, 11, 101, 12900, 'pending', '2026-12-01'),
			(1003, 12, 102, 89900, 'paid', '2026-12-10');`,
		`INSERT INTO order_items VALUES
			(1, 1000, 'SEAT-PRO', 5, 4900),
			(2, 1000, 'SSO-ADDON', 1, 5400),
			(3, 1001, 'CLUSTER-XL', 1, 49900),
			(4, 1002, 'STORAGE-1TB', 1, 12900),
			(5, 1003, 'GPU-PACK', 2, 44950);`,
		`INSERT INTO invoices VALUES
			(500, 1000, 29900, '2026-11-01'),
			(501, 1001, 49900, '2026-11-15'),
			(502, 1003, 89900, '2026-12-10');`,
		`INSERT INTO audit_events VALUES
			('alice@linearity.dev', 'project.created', '2026-11-01'),
			('carla@northstar.ai', 'order.paid', '2026-12-10');`,
	}
	for _, st := range stmts {
		if _, err := conn.Exec(st); err != nil {
			return "", fmt.Errorf("seed demo (%s): %w", st[:min(32, len(st))], err)
		}
	}
	return tmp, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
