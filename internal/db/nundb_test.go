package db

import (
	"bufio"
	"context"
	"io"
	"net"
	"sort"
	"strings"
	"testing"
)

func startFakeNunDB(t *testing.T, kv map[string]string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimSpace(line)
					switch {
					case strings.HasPrefix(line, "auth "):
						_, _ = io.WriteString(c, "valid auth\n")
					case strings.HasPrefix(line, "use-db "):
						_, _ = io.WriteString(c, "ok\n")
					case line == "keys":
						keys := make([]string, 0, len(kv))
						for k := range kv {
							keys = append(keys, k)
						}
						sort.Strings(keys)
						_, _ = io.WriteString(c, "keys "+strings.Join(keys, ",")+"\n")
					case strings.HasPrefix(line, "get "):
						k := strings.TrimPrefix(line, "get ")
						if v, ok := kv[k]; ok {
							_, _ = io.WriteString(c, "value "+v+"\n")
						} else {
							_, _ = io.WriteString(c, "empty\n")
						}
					default:
						_, _ = io.WriteString(c, "error unsupported\n")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestNunDBIntrospectAndPIIMask(t *testing.T) {
	addr := startFakeNunDB(t, map[string]string{
		"users:1":    `{"id":1,"email":"ada@acme.io","api_token":"tok_secret"}`,
		"orders:100": `{"id":100,"user_id":1,"total_cents":29900}`,
		"$$token":    `super-admin-token`,
	})

	ctx := context.Background()
	drv, err := Open(ctx, "nundb", "nundb://admin:pwd@"+addr+"/app?token=t1", ConnectOpts{})
	if err != nil {
		t.Fatalf("open nundb: %v", err)
	}
	defer drv.Close()

	sc, err := drv.Introspect(ctx, nil)
	if err != nil {
		t.Fatalf("introspect: %v", err)
	}
	if sc.Engine != "nundb" || len(sc.Tables) != 3 {
		t.Fatalf("expected 3 grouped tables ($$secure, orders, users), got %d (%+v)", len(sc.Tables), sc.Tables)
	}

	page, err := drv.PreviewRows(ctx, RowQuery{TableID: "app.users", MaskPII: true})
	if err != nil {
		t.Fatalf("preview users: %v", err)
	}
	if len(page.Rows) != 1 || page.Rows[0]["api_token"] != PIIMask {
		t.Fatalf("expected api_token masked, got %+v", page.Rows)
	}

	secPage, err := drv.PreviewRows(ctx, RowQuery{TableID: "app.$$secure", MaskPII: true})
	if err != nil {
		t.Fatalf("preview $$secure: %v", err)
	}
	if len(secPage.Rows) != 1 || secPage.Rows[0]["value"] != PIIMask {
		t.Fatalf("expected $$token masked, got %+v", secPage.Rows)
	}
}
