// Command pageserver serves the approval page. It runs apart from the control
// server, ideally on infrastructure the customer owns, because an attacker who
// can change this page can change what approvers see.
package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"countersign/packages/pages"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "health" {
		if err := pages.Healthy("http://127.0.0.1:8081/healthz"); err != nil {
			log.Fatal(err)
		}
		return
	}
	control := os.Getenv("CONTROL_ORIGIN")
	mux := http.NewServeMux()
	files, err := pages.Handler(os.Getenv("STATIC_DIR"), control)
	if err != nil || control == "" {
		log.Fatal("set STATIC_DIR and CONTROL_ORIGIN: ", err)
	}
	mux.HandleFunc("GET /config.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"control":"` + control + `"}`))
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.Handle("/", files)
	listen := os.Getenv("LISTEN")
	if listen == "" {
		listen = ":8081"
	}
	log.Fatal((&http.Server{Addr: listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second}).ListenAndServe())
}
