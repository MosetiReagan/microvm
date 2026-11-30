package api

import (
	"embed"
	"net/http"
)

//go:embed openapi.json capabilities.json
var contract embed.FS

func (s *Server) contractRoutes() {
	for _, name := range []string{"openapi.json", "capabilities.json"} {
		name := name
		s.mux.HandleFunc("GET /api/v1/"+name, func(w http.ResponseWriter, r *http.Request) {
			b, err := contract.ReadFile(name)
			if err != nil {
				writeError(w, 500, "contract unavailable")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(b)
		})
	}
}
