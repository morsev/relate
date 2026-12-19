//go:build js && wasm

package main

import (
	"encoding/json"
	"syscall/js"

	"relate/internal/ddl"
	"relate/internal/graph"
	"relate/internal/schema"
)

func main() {
	eng := graph.NewEngine()
	api := js.Global().Get("Object").New()

	api.Set("setViewport", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			eng.SetViewport(args[0].Float(), args[1].Float())
		}
		return nil
	}))

	api.Set("loadSchema", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return "missing schema json"
		}
		var db schema.DatabaseSchema
		if err := json.Unmarshal([]byte(args[0].String()), &db); err != nil {
			return err.Error()
		}
		var saved map[string]graph.Vec2
		if len(args) >= 2 && args[1].String() != "" && args[1].String() != "null" {
			_ = json.Unmarshal([]byte(args[1].String()), &saved)
		}
		eng.LoadSchema(db, saved)
		return ""
	}))

	api.Set("parseSQL", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"error":"missing sql text"}`
		}
		name := "offline.sql"
		if len(args) >= 2 && args[1].String() != "" {
			name = args[1].String()
		}
		db, err := ddl.ParseSQL(args[0].String(), name)
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			return string(b)
		}
		eng.LoadSchema(db, nil)
		b, _ := json.Marshal(map[string]any{"schema": db})
		return string(b)
	}))

	api.Set("diffSQL", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 1 {
			return `{"error":"missing sql text"}`
		}
		other, err := ddl.ParseSQL(args[0].String(), "diff.sql")
		if err != nil {
			b, _ := json.Marshal(map[string]string{"error": err.Error()})
			return string(b)
		}
		diff := eng.ApplyDiff(other)
		b, _ := json.Marshal(diff)
		return string(b)
	}))

	api.Set("clearDiff", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.ClearDiff()
		return nil
	}))

	api.Set("onPointerDown", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 4 {
			eng.OnPointerDown(args[0].Float(), args[1].Float(), args[2].Int(), args[3].Bool())
		}
		return nil
	}))

	api.Set("onPointerMove", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			eng.OnPointerMove(args[0].Float(), args[1].Float())
		}
		return nil
	}))

	api.Set("onPointerUp", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.OnPointerUp()
		return nil
	}))

	api.Set("onWheel", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 5 {
			eng.OnWheel(args[0].Float(), args[1].Float(), args[2].Bool(), args[3].Float(), args[4].Float())
		}
		return nil
	}))

	api.Set("clear", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.Clear()
		return nil
	}))

	api.Set("fitToView", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.FitToView()
		return nil
	}))

	api.Set("setLayoutMode", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			eng.SetLayoutMode(args[0].String())
		}
		return nil
	}))

	api.Set("rearrange", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.Rearrange()
		return nil
	}))

	api.Set("focusOnTable", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			return eng.FocusOnTable(args[0].String())
		}
		return false
	}))

	api.Set("setFocusNeighborhood", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 2 {
			eng.SetFocusNeighborhood(args[0].String(), args[1].Int())
		}
		return nil
	}))

	api.Set("setShowVirtual", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) >= 1 {
			eng.SetShowVirtual(args[0].Bool())
		}
		return nil
	}))

	api.Set("computeJoinPath", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 {
			return ""
		}
		jp, ok := eng.ComputeJoinPath(args[0].String(), args[1].String())
		if !ok {
			return ""
		}
		b, _ := json.Marshal(jp)
		return string(b)
	}))

	api.Set("clearJoinPath", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		eng.ClearJoinPath()
		return nil
	}))

	api.Set("searchTables", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b, _ := json.Marshal(eng.SearchTables())
		return string(b)
	}))

	api.Set("savedPositions", js.FuncOf(func(_ js.Value, _ []js.Value) any {
		b, _ := json.Marshal(eng.SavedPositions())
		return string(b)
	}))

	api.Set("getRenderState", js.FuncOf(func(_ js.Value, args []js.Value) any {
		force := len(args) >= 1 && args[0].Bool()
		if !force && !eng.IsDirty() {
			return ""
		}
		b, err := json.Marshal(eng.GetRenderState())
		if err != nil {
			return ""
		}
		return string(b)
	}))

	js.Global().Set("RelateEngine", api)
	select {}
}
