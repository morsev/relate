package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"relate/internal/db"
	"relate/internal/graph"
)

// ConnectionProfile is a saved database profile (DSN encrypted at rest via DPAPI on Windows).
type ConnectionProfile struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Engine    string        `json:"engine"`
	DSN       string        `json:"dsn,omitempty"`
	SSH       *db.SSHConfig `json:"ssh,omitempty"`
	UpdatedAt int64         `json:"updatedAt"`
}

type storedProfile struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Engine    string        `json:"engine"`
	EncDSN    string        `json:"encDsn"`
	SSH       *db.SSHConfig `json:"ssh,omitempty"`
	UpdatedAt int64         `json:"updatedAt"`
}

// Store manages saved connections and per-database table layout coordinates in %APPDATA%\Relate.
type Store struct {
	mu         sync.Mutex
	baseDir    string
	layoutsDir string
	connsPath  string
	profiles   []storedProfile
}

// DefaultDir returns %APPDATA%\Relate (or ~/.config/relate on Unix).
func DefaultDir() string {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		return filepath.Join(cfg, "Relate")
	}
	return ".relate"
}

// NewStore opens or initializes a Relate store in baseDir.
func NewStore(baseDir string) (*Store, error) {
	layoutsDir := filepath.Join(baseDir, "layouts")
	if err := os.MkdirAll(layoutsDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		baseDir:    baseDir,
		layoutsDir: layoutsDir,
		connsPath:  filepath.Join(baseDir, "connections.json"),
	}
	if data, err := os.ReadFile(s.connsPath); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &s.profiles)
	}
	return s, nil
}

// ListConnections returns saved profiles without exposing raw DSN credentials.
func (s *Store) ListConnections() []ConnectionProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]ConnectionProfile, 0, len(s.profiles))
	for _, p := range s.profiles {
		out = append(out, ConnectionProfile{
			ID:        p.ID,
			Name:      p.Name,
			Engine:    p.Engine,
			UpdatedAt: p.UpdatedAt,
		})
	}
	return out
}

// GetConnection returns a saved profile with its decrypted DSN.
func (s *Store) GetConnection(id string) (ConnectionProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.profiles {
		if p.ID == id {
			dsn, err := decryptSecret(p.EncDSN)
			if err != nil {
				return ConnectionProfile{}, err
			}
			return ConnectionProfile{
				ID:        p.ID,
				Name:      p.Name,
				Engine:    p.Engine,
				DSN:       dsn,
				SSH:       p.SSH,
				UpdatedAt: p.UpdatedAt,
			}, nil
		}
	}
	return ConnectionProfile{}, os.ErrNotExist
}

// SaveConnection encrypts the DSN and atomically saves or updates a profile.
func (s *Store) SaveConnection(prof ConnectionProfile) (ConnectionProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name := strings.TrimSpace(prof.Name)
	if name == "" {
		name = prof.Engine + "-db"
	}
	id := prof.ID
	if id == "" {
		id = fmt.Sprintf("conn-%d", time.Now().UnixNano())
	}
	enc, err := encryptSecret(prof.DSN)
	if err != nil {
		return ConnectionProfile{}, err
	}
	now := time.Now().UnixMilli()
	sp := storedProfile{
		ID:        id,
		Name:      name,
		Engine:    prof.Engine,
		EncDSN:    enc,
		SSH:       prof.SSH,
		UpdatedAt: now,
	}

	replaced := false
	for i := range s.profiles {
		if s.profiles[i].ID == id {
			s.profiles[i] = sp
			replaced = true
			break
		}
	}
	if !replaced {
		s.profiles = append([]storedProfile{sp}, s.profiles...)
	}
	if err := s.flushConnections(); err != nil {
		return ConnectionProfile{}, err
	}
	return ConnectionProfile{ID: id, Name: name, Engine: prof.Engine, UpdatedAt: now}, nil
}

// DeleteConnection removes a saved profile by ID.
func (s *Store) DeleteConnection(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.profiles {
		if s.profiles[i].ID == id {
			s.profiles = append(s.profiles[:i], s.profiles[i+1:]...)
			return s.flushConnections()
		}
	}
	return os.ErrNotExist
}

func (s *Store) flushConnections() error {
	b, err := json.MarshalIndent(s.profiles, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(s.connsPath, b)
}

func layoutKey(dbKey string) string {
	h := sha256.Sum256([]byte(dbKey))
	return hex.EncodeToString(h[:12])
}

// LoadLayout loads saved table positions for a database key.
func (s *Store) LoadLayout(dbKey string) map[string]graph.Vec2 {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.layoutsDir, layoutKey(dbKey)+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out map[string]graph.Vec2
	if err := json.Unmarshal(data, &out); err != nil {
		return nil
	}
	return out
}

// SaveLayout atomically persists table positions for a database key.
func (s *Store) SaveLayout(dbKey string, pos map[string]graph.Vec2) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.MarshalIndent(pos, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(s.layoutsDir, layoutKey(dbKey)+".json"), b)
}

func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return os.WriteFile(path, data, 0o600)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return os.WriteFile(path, data, 0o600)
	}
	return nil
}
