package server

import (
	"encoding/json"
	"io"
	"net/http"
)

func (s *Server) handleAutostartGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.autostart.Status())
}

func (s *Server) handleAutostartPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "JSON inválido"})
		return
	}
	if body.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "informe enabled (true ou false)"})
		return
	}

	var err error
	if *body.Enabled {
		err = s.autostart.Enable()
	} else {
		err = s.autostart.Disable()
	}

	st := s.autostart.Status()
	if err != nil {
		// Erros não derrubam o servidor: viram o mesmo JSON de estado, com
		// available/error preenchidos, e um status HTTP de conflito.
		st.Error = err.Error()
		writeJSON(w, http.StatusConflict, st)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
