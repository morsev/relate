package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"relate/internal/db"
	"relate/internal/ddl"
	"relate/internal/graph"
	"relate/internal/render"
	"relate/internal/schema"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}
	var err error
	switch strings.ToLower(os.Args[1]) {
	case "export":
		err = runExport(os.Args[2:])
	case "health":
		err = runHealth(os.Args[2:])
	case "diff":
		err = runDiff(os.Args[2:])
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		printUsage()
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Relate CLI - headless SQL schema visualizer, health x-ray & diff

Usage:
  relate-cli export (--dsn <uri> [--engine pg|mysql|sqlite|mssql|oracle] | --sql <schema.sql>) --out <out.png|out.mmd> [--scale 2] [--grid]
  relate-cli health (--dsn <uri> | --sql <schema.sql>)
  relate-cli diff   --base <a.sql> --target <b.sql>`)
}

func loadSchemaInput(engine, dsn, sqlPath string) (schema.DatabaseSchema, error) {
	if strings.TrimSpace(sqlPath) != "" {
		raw, err := os.ReadFile(sqlPath)
		if err != nil {
			return schema.DatabaseSchema{}, err
		}
		return ddl.ParseSQL(string(raw), filepath.Base(sqlPath))
	}
	if strings.TrimSpace(dsn) != "" {
		drv, err := db.Open(context.Background(), engine, dsn, db.ConnectOpts{})
		if err != nil {
			return schema.DatabaseSchema{}, err
		}
		defer drv.Close()
		return drv.Introspect(context.Background(), nil)
	}
	return schema.DatabaseSchema{}, fmt.Errorf("either --dsn or --sql is required")
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	engine := fs.String("engine", "", "Database engine (postgres|mysql|sqlite|mssql|oracle)")
	dsn := fs.String("dsn", "", "Read-only database DSN")
	sqlPath := fs.String("sql", "", "Path to .sql DDL file")
	outPath := fs.String("out", "", "Output path (.png or .mmd)")
	scale := fs.Float64("scale", 2.0, "PNG HiDPI scale")
	grid := fs.Bool("grid", true, "Show subtle dot grid")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outPath == "" {
		return fmt.Errorf("--out is required")
	}
	sc, err := loadSchemaInput(*engine, *dsn, *sqlPath)
	if err != nil {
		return err
	}
	var outBytes []byte
	if strings.HasSuffix(strings.ToLower(*outPath), ".mmd") {
		outBytes = []byte(render.RenderMermaidERD(sc))
	} else {
		outBytes, err = render.RenderSchemaToPNG(sc, render.Options{Scale: *scale, Padding: 64, ShowGrid: *grid})
		if err != nil {
			return err
		}
	}
	if dir := filepath.Dir(*outPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	if err := os.WriteFile(*outPath, outBytes, 0o644); err != nil {
		return err
	}
	fmt.Printf("exported %s (%d tables, %d relations) -> %s (%d bytes)\n", sc.Name, len(sc.Tables), len(sc.Relations), *outPath, len(outBytes))
	return nil
}

func runHealth(args []string) error {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	engine := fs.String("engine", "", "Database engine")
	dsn := fs.String("dsn", "", "Read-only database DSN")
	sqlPath := fs.String("sql", "", "Path to .sql DDL file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	sc, err := loadSchemaInput(*engine, *dsn, *sqlPath)
	if err != nil {
		return err
	}
	findings := graph.AnalyzeHealth(sc)
	for _, f := range findings {
		fmt.Printf("[%s] %-14s %s\n", f.Severity, f.Kind, f.Message)
	}
	fmt.Printf("total: %d health finding(s) across %d tables\n", len(findings), len(sc.Tables))
	return nil
}

func runDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	basePath := fs.String("base", "", "Base .sql schema")
	targetPath := fs.String("target", "", "Target .sql schema")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *basePath == "" || *targetPath == "" {
		return fmt.Errorf("--base and --target are required")
	}
	baseSc, err := loadSchemaInput("", "", *basePath)
	if err != nil {
		return err
	}
	targetSc, err := loadSchemaInput("", "", *targetPath)
	if err != nil {
		return err
	}
	diff := graph.DiffSchemas(baseSc, targetSc)
	b, _ := json.MarshalIndent(diff, "", "  ")
	fmt.Println(string(b))
	return nil
}
