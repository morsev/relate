package main

import (
	"flag"
	"io/fs"
	"log"
	"net/http"

	"relate/internal/api"
	"relate/internal/storage"
	webassets "relate/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	dataDir := flag.String("data", storage.DefaultDir(), "Relate data directory")
	flag.Parse()

	store, err := storage.NewStore(*dataDir)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	apiSrv := api.NewServer(store)
	defer apiSrv.Close()

	staticFS, err := fs.Sub(webassets.FS, ".")
	if err != nil {
		log.Fatalf("static fs: %v", err)
	}
	fileServer := http.FileServer(http.FS(staticFS))

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if apiSrv.ServeAPI(w, r) {
			return
		}
		if r.URL.Path == "/main.wasm" {
			w.Header().Set("Content-Type", "application/wasm")
		}
		fileServer.ServeHTTP(w, r)
	})

	log.Printf("Relate dev server listening on http://%s", *addr)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}
