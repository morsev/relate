<div align="center">
  <img src="web/icon.svg" width="56" alt="Relate Logo" />
  <h1>Relate</h1>
  <p>Minimalist, read-only SQL database visualizer powered by Go, WebAssembly &amp; WebView2</p>
</div>

## Highlights

- **5 Major SQL Engines + SSH Tunnel (Zero CGO):** PostgreSQL (`pgx`), MySQL/MariaDB, SQLite (`modernc.org/sqlite`), SQL Server (`go-mssqldb`), and Oracle (`go-ora/v2`), plus transparent SSH bastion tunneling and offline `.sql` DDL parsing directly in WASM.
- **Built for Massive Production Databases:** Zero `COUNT(*)` (catalog row estimates only), strict `READ ONLY` sessions with `5s` timeout, keyset pagination (`LIMIT 50`), viewport culling, 3-tier zoom LOD (`cluster` / `compact` / `full`), and N-hop neighborhood focus mode.
- **100% Visual Inspection:** Click any table to preview live rows with automatic PII masking (`••••`), click any FK cell to **Follow FK** directly to the referenced row, or click any PK to trace a **1-Record Lineage Graph** (`parents ← record → children`).
- **Schema Intelligence:** Shortest Join Path + generated `SELECT ... JOIN ...` SQL, optional inferred virtual `*_id` relations (dashed), zero-cost Catalog Health X-Ray (`fk_no_index`, `no_pk`, `orphan`, `unused_index`), and visual Schema Diff.
- **Headless CLI Export:** `relate-cli.exe export` to 2x HiDPI dark-mode PNG or Mermaid ERD, plus `health` and `diff`.

## Quick Start

```powershell
.\build.ps1
.\relate.exe          # Native WebView2 desktop app
go run ./cmd/server   # Local HTTP server at http://127.0.0.1:8080
```

### CLI Examples

```powershell
.\relate-cli.exe export --sql schema.sql --out erd.png --scale 2 --grid
.\relate-cli.exe export --dsn "postgres://reader:pass@host:5432/app" --out erd.mmd
.\relate-cli.exe health --sql schema.sql
.\relate-cli.exe diff --base prod.sql --target staging.sql
```
