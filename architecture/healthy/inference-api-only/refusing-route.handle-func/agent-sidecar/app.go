package app

import "net/http"

func routes(mux *http.ServeMux) {
	mux.HandleFunc("/api/chat", chatNotServed)
}
