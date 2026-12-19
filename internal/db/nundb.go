package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	nundb "github.com/relate-dev/nundb-go"

	"relate/internal/schema"
)

type nundbDriver struct {
	client  *nundb.Client
	tunnel  *SSHTunnel
	timeout time.Duration
	dbName  string

	mu     sync.RWMutex
	groups map[string][]string // groupName -> sorted keys
}

func (d *nundbDriver) Engine() string { return "nundb" }

func (d *nundbDriver) Connect(ctx context.Context, dsn string, opts ConnectOpts) error {
	d.timeout = opts.Timeout
	if d.timeout <= 0 {
		d.timeout = DefaultQueryTimeout
	}

	addr, transport, user, pwd, dbName, dbToken, err := parseNunDBDSN(dsn)
	if err != nil {
		return err
	}

	if opts.SSH != nil && transport == nundb.TransportTCP {
		tun, err := OpenSSHTunnel(*opts.SSH)
		if err != nil {
			return err
		}
		d.tunnel = tun
		addr = tun.LocalAddr()
	}

	dialOpts := []nundb.Option{
		nundb.WithTransport(transport),
		nundb.WithTimeout(d.timeout),
		nundb.WithReadOnly(true),
	}
	if user != "" || pwd != "" {
		dialOpts = append(dialOpts, nundb.WithAuth(user, pwd))
	}
	if dbName != "" {
		dialOpts = append(dialOpts, nundb.WithDatabase(dbName, dbToken))
	}

	client, err := nundb.Dial(ctx, addr, dialOpts...)
	if err != nil {
		if d.tunnel != nil {
			_ = d.tunnel.Close()
		}
		return err
	}
	d.client = client
	d.dbName = dbName
	if d.dbName == "" {
		d.dbName = "default"
	}
	return nil
}

func (d *nundbDriver) Close() error {
	var err error
	if d.client != nil {
		err = d.client.Close()
	}
	if d.tunnel != nil {
		_ = d.tunnel.Close()
	}
	return err
}

func (d *nundbDriver) Introspect(ctx context.Context, _ []string) (schema.DatabaseSchema, error) {
	qctx, cancel := context.WithTimeout(ctx, d.timeout*2)
	defer cancel()

	keys, err := d.client.Keys(qctx, "")
	if err != nil {
		return schema.DatabaseSchema{}, err
	}
	sort.Strings(keys)

	groups := make(map[string][]string)
	for _, k := range keys {
		g := nunKeyGroup(k)
		groups[g] = append(groups[g], k)
	}

	d.mu.Lock()
	d.groups = groups
	d.mu.Unlock()

	groupNames := make([]string, 0, len(groups))
	for g := range groups {
		groupNames = append(groupNames, g)
	}
	sort.Strings(groupNames)

	scName := d.dbName
	tables := make([]schema.Table, 0, len(groupNames))

	for _, g := range groupNames {
		gKeys := groups[g]
		colTypes := make(map[string]string)
		colOrder := make([]string, 0)
		seenCol := make(map[string]bool)
		isJSONGroup := false

		// Sample up to 20 keys per group to infer JSON schema without overloading the server.
		sampleMax := len(gKeys)
		if sampleMax > 20 {
			sampleMax = 20
		}
		for i := 0; i < sampleMax; i++ {
			val, err := d.client.Get(qctx, gKeys[i])
			if err != nil {
				continue
			}
			var obj map[string]any
			if strings.HasPrefix(strings.TrimSpace(val), "{") && json.Unmarshal([]byte(val), &obj) == nil {
				isJSONGroup = true
				objKeys := make([]string, 0, len(obj))
				for k := range obj {
					objKeys = append(objKeys, k)
				}
				sort.Strings(objKeys)
				for _, ck := range objKeys {
					if !seenCol[ck] {
						seenCol[ck] = true
						colOrder = append(colOrder, ck)
					}
					if colTypes[ck] == "" || colTypes[ck] == "null" {
						colTypes[ck] = inferJSONType(obj[ck])
					}
				}
			}
		}

		cols := []schema.Column{
			{Name: "_key", Type: "key", IsPK: true, Nullable: false},
		}
		if isJSONGroup {
			for _, cn := range colOrder {
				t := colTypes[cn]
				if t == "" {
					t = "any"
				}
				cols = append(cols, schema.Column{
					Name:     cn,
					Type:     t,
					Nullable: true,
				})
			}
		} else {
			cols = append(cols, schema.Column{
				Name:     "value",
				Type:     "text",
				Nullable: true,
			})
		}

		tables = append(tables, schema.Table{
			ID:          scName + "." + g,
			Schema:      scName,
			Name:        g,
			Columns:     cols,
			RowEstimate: int64(len(gKeys)),
		})
	}

	return schema.DatabaseSchema{
		Engine: "nundb",
		Name:   scName,
		Tables: tables,
	}, nil
}

func (d *nundbDriver) PreviewRows(ctx context.Context, req RowQuery) (RowPage, error) {
	qctx, cancel := context.WithTimeout(ctx, d.timeout*2)
	defer cancel()

	_, grp := splitTableID(req.TableID)
	d.mu.RLock()
	gKeys := append([]string(nil), d.groups[grp]...)
	d.mu.RUnlock()

	limit := req.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	cursorStr := ""
	if req.Cursor != nil {
		cursorStr = fmt.Sprint(req.Cursor)
	}

	var rows []map[string]any
	colSet := map[string]bool{"_key": true}
	colOrder := []string{"_key"}
	hasMore := false

	for _, k := range gKeys {
		if cursorStr != "" && k <= cursorStr {
			continue
		}
		val, err := d.client.Get(qctx, k)
		if err != nil {
			continue
		}
		row := nunValueToRow(k, val, req.MaskPII)
		if req.FilterCol != "" && req.FilterVal != "" {
			if fmt.Sprint(row[req.FilterCol]) != req.FilterVal {
				continue
			}
		}
		if len(rows) >= limit {
			hasMore = true
			break
		}
		for col := range row {
			if !colSet[col] {
				colSet[col] = true
				colOrder = append(colOrder, col)
			}
		}
		rows = append(rows, row)
	}

	sort.Strings(colOrder[1:])
	masked := MaskRows(colOrder, rows, req.MaskPII)

	var nextCursor any
	if hasMore && len(rows) > 0 {
		nextCursor = rows[len(rows)-1]["_key"]
	}

	return RowPage{
		TableID:    req.TableID,
		Columns:    colOrder,
		Rows:       rows,
		NextCursor: nextCursor,
		HasMore:    hasMore,
		MaskedCols: masked,
	}, nil
}

func (d *nundbDriver) FollowFK(ctx context.Context, tableID, col string, val any, maskPII bool) (RowPage, error) {
	return d.PreviewRows(ctx, RowQuery{
		TableID:   tableID,
		FilterCol: col,
		FilterVal: fmt.Sprint(val),
		Limit:     50,
		MaskPII:   maskPII,
	})
}

func (d *nundbDriver) RecordLineage(ctx context.Context, dbSchema schema.DatabaseSchema, tableID, pkCol string, pkVal any, maskPII bool) (schema.LineageGraph, error) {
	if pkCol == "" {
		pkCol = "_key"
	}
	rootPage, err := d.FollowFK(ctx, tableID, pkCol, pkVal, maskPII)
	if err != nil {
		return schema.LineageGraph{}, err
	}
	if len(rootPage.Rows) == 0 {
		return schema.LineageGraph{}, fmt.Errorf("record %s.%s=%v not found", tableID, pkCol, pkVal)
	}

	rootNodeID := fmt.Sprintf("%s#%v", tableID, pkVal)
	graph := schema.LineageGraph{
		RootID: rootNodeID,
		Nodes: []schema.LineageNode{{
			ID:      rootNodeID,
			TableID: tableID,
			PKCol:   pkCol,
			PKVal:   pkVal,
			Preview: compactPreview(rootPage.Rows[0]),
			Depth:   0,
		}},
	}
	seenNode := map[string]bool{rootNodeID: true}
	rootRow := rootPage.Rows[0]

	for _, rel := range dbSchema.Relations {
		if rel.FromTable == tableID {
			fkVal, ok := rootRow[rel.FromCol]
			if !ok || fkVal == nil {
				continue
			}
			pPage, err := d.FollowFK(ctx, rel.ToTable, rel.ToCol, fkVal, maskPII)
			if err != nil || len(pPage.Rows) == 0 {
				continue
			}
			for i, r := range pPage.Rows {
				if i >= 5 {
					break
				}
				v := r["_key"]
				nid := fmt.Sprintf("%s#%v", rel.ToTable, v)
				if !seenNode[nid] {
					seenNode[nid] = true
					graph.Nodes = append(graph.Nodes, schema.LineageNode{
						ID:      nid,
						TableID: rel.ToTable,
						PKCol:   "_key",
						PKVal:   v,
						Preview: compactPreview(r),
						Depth:   -1,
					})
				}
				graph.Edges = append(graph.Edges, schema.LineageEdge{
					FromID:  rootNodeID,
					ToID:    nid,
					FromCol: rel.FromCol,
					ToCol:   rel.ToCol,
				})
			}
		} else if rel.ToTable == tableID {
			refVal, ok := rootRow[rel.ToCol]
			if !ok || refVal == nil {
				continue
			}
			cPage, err := d.FollowFK(ctx, rel.FromTable, rel.FromCol, refVal, maskPII)
			if err != nil || len(cPage.Rows) == 0 {
				continue
			}
			for i, r := range cPage.Rows {
				if i >= 8 {
					break
				}
				v := r["_key"]
				nid := fmt.Sprintf("%s#%v", rel.FromTable, v)
				if !seenNode[nid] {
					seenNode[nid] = true
					graph.Nodes = append(graph.Nodes, schema.LineageNode{
						ID:      nid,
						TableID: rel.FromTable,
						PKCol:   "_key",
						PKVal:   v,
						Preview: compactPreview(r),
						Depth:   1,
					})
				}
				graph.Edges = append(graph.Edges, schema.LineageEdge{
					FromID:  nid,
					ToID:    rootNodeID,
					FromCol: rel.FromCol,
					ToCol:   rel.ToCol,
				})
			}
		}
	}
	return graph, nil
}

func nunKeyGroup(key string) string {
	if strings.HasPrefix(key, "$$") {
		return "$$secure"
	}
	for _, sep := range []string{":", "/", "."} {
		if idx := strings.Index(key, sep); idx > 0 {
			return key[:idx]
		}
	}
	return "root"
}

func nunValueToRow(key, val string, maskPII bool) map[string]any {
	row := map[string]any{"_key": key}
	if maskPII && strings.HasPrefix(key, "$$") {
		row["value"] = PIIMask
		return row
	}
	var obj map[string]any
	if strings.HasPrefix(strings.TrimSpace(val), "{") && json.Unmarshal([]byte(val), &obj) == nil {
		for k, v := range obj {
			row[k] = v
		}
		return row
	}
	row["value"] = val
	return row
}

func inferJSONType(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		if x == float64(int64(x)) {
			return "integer"
		}
		return "float"
	case string:
		return "text"
	case []any:
		return "array"
	case map[string]any:
		return "json"
	default:
		return "any"
	}
}

func parseNunDBDSN(raw string) (addr string, transport nundb.Transport, user, pwd, dbName, dbToken string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nundb.TransportTCP, "", "", "", "", fmt.Errorf("empty nundb DSN")
	}

	if !strings.Contains(raw, "://") {
		return raw, nundb.TransportTCP, "", "", "default", "", nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", nundb.TransportTCP, "", "", "", "", fmt.Errorf("invalid nundb DSN: %w", err)
	}

	switch strings.ToLower(u.Scheme) {
	case "nundb+http", "http":
		transport = nundb.TransportHTTP
		host := u.Host
		if !strings.Contains(host, ":") {
			host += ":3013"
		}
		addr = "http://" + host
	case "nundb+https", "https":
		transport = nundb.TransportHTTP
		addr = "https://" + u.Host
	default:
		transport = nundb.TransportTCP
		addr = u.Host
		if !strings.Contains(addr, ":") {
			addr += ":3014"
		}
	}

	if u.User != nil {
		user = u.User.Username()
		pwd, _ = u.User.Password()
	}
	dbName = strings.Trim(u.Path, "/")
	dbToken = u.Query().Get("token")
	return addr, transport, user, pwd, dbName, dbToken, nil
}
