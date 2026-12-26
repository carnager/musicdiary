package server

import (
	"errors"
	"net/http"
	"os"

	"musicdiary/internal/backup"
)

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	files, err := s.bak.List()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"days": s.bak.Days(), "keep": s.bak.Keep(), "dir": s.bak.Dir(), "error": s.bak.Error(), "backups": files,
	})
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	f, err := s.bak.Create(r.Context())
	switch {
	case errors.Is(err, backup.ErrBusy):
		apiError(w, 409, err.Error())
	case err != nil:
		// Only admins get here, and the reason is what they need.
		apiError(w, 500, "Backup failed: "+err.Error())
	default:
		writeJSON(w, 201, f)
	}
}

func (s *Server) handleBackupFile(w http.ResponseWriter, r *http.Request) {
	path, ok := s.bak.Path(r.PathValue("name"))
	if !ok {
		apiError(w, 404, "not found")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		apiError(w, 404, "not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+info.Name()+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", info.ModTime(), f)
}
