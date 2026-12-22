// Package photo is the Photo Storage Service (runs on Computer B).
// It stores the real image files on disk and keeps its own in-memory cache.
// It knows nothing about metadata: it only maps an image id to bytes.
package photo

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"haystack/cache"
)

const maxPhotoSize = 10 * 1024 * 1024 // 10 MB

// Ids are 32 hexadecimal characters. Checking this also stops path tricks like "../".
var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Server holds the folder with the image files and the photo cache.
type Server struct {
	dir   string
	cache *cache.Cache[[]byte]
}

// NewServer creates the service. Images are stored in dir.
func NewServer(dir string, cacheCapacity int) *Server {
	return &Server{dir: dir, cache: cache.New[[]byte](cacheCapacity)}
}

// Routes returns the HTTP handler with all endpoints.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /photos/{id}", s.savePhoto)
	mux.HandleFunc("GET /photos/{id}", s.getPhoto)
	mux.HandleFunc("DELETE /photos/{id}", s.deletePhoto)
	mux.HandleFunc("GET /cache/stats", s.cacheStats)
	return mux
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"detail": message})
}

// photoPath checks the id from the URL and returns it with the file path.
// If the id is invalid it sends the error answer itself and returns ok = false.
func (s *Server) photoPath(w http.ResponseWriter, r *http.Request) (id string, path string, ok bool) {
	id = r.PathValue("id")
	if !idPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Invalid photo id")
		return "", "", false
	}
	return id, filepath.Join(s.dir, id), true
}

// savePhoto: PUT /photos/{id}  (the body is the image)
func (s *Server) savePhoto(w http.ResponseWriter, r *http.Request) {
	id, path, ok := s.photoPath(w, r)
	if !ok {
		return
	}

	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhotoSize))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "Photo is too large")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "Could not read the request body")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "Empty photo")
		return
	}

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not create the photo folder")
		return
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the photo")
		return
	}
	s.cache.Delete(id) // never keep an old cached copy of this id

	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "size": len(data)})
}

// getPhoto: GET /photos/{id}. Looks in the cache first, then on disk.
func (s *Server) getPhoto(w http.ResponseWriter, r *http.Request) {
	id, path, ok := s.photoPath(w, r)
	if !ok {
		return
	}

	data, hit := s.cache.Get(id)
	status := "HIT"
	if !hit { // cache miss: read the file from disk
		status = "MISS"
		var err error
		data, err = os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "Photo not found")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Could not read the photo")
			return
		}
		s.cache.Put(id, data)
	}
	log.Printf("GET photo %s: cache %s", id, status)

	w.Header().Set("X-Photo-Cache", status)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(data)
}

// deletePhoto: DELETE /photos/{id}. Removes the file and the cached copy.
func (s *Server) deletePhoto(w http.ResponseWriter, r *http.Request) {
	id, path, ok := s.photoPath(w, r)
	if !ok {
		return
	}

	err := os.Remove(path)
	s.cache.Delete(id) // invalidate the cache in every case
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, http.StatusNotFound, "Photo not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not delete the photo")
		return
	}
	log.Printf("DELETE photo %s", id)
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

// cacheStats: GET /cache/stats
func (s *Server) cacheStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cache.Stats())
}
