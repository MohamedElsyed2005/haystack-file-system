// Package directory is the Directory Service (runs on Computer A).
// It keeps the metadata of every image in a JSON file (with an in-memory cache in front of it)
// and talks to the Photo Storage Service over HTTP to store, fetch and delete the image bytes.
package directory

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"haystack/cache"
)

// MaxImageSize is the largest upload we accept (5 MB).
const MaxImageSize = 5 * 1024 * 1024

// A fixed-width time format, so the text sorts in the same order as the time.
const timeFormat = "2006-01-02T15:04:05.000000000Z07:00"

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Metadata describes one image. It is stored in the JSON file.
type Metadata struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	UploadedAt  string `json:"uploaded_at"`
}

// Server holds everything the Directory Service needs.
type Server struct {
	metadataFile string                // path of the JSON file
	photoURL     string                // address of the Photo Service, e.g. http://192.168.1.20:8002
	client       *http.Client          // used to call the Photo Service (with a timeout)
	cache        *cache.Cache[Metadata] // the directory cache
	fileMu       sync.Mutex            // only one goroutine at a time may use the JSON file
}

// NewServer creates the service.
func NewServer(metadataFile, photoURL string, cacheCapacity int) *Server {
	return &Server{
		metadataFile: metadataFile,
		photoURL:     strings.TrimRight(photoURL, "/"),
		client:       &http.Client{Timeout: 3 * time.Second}, // do not wait forever for a dead computer
		cache:        cache.New[Metadata](cacheCapacity),
	}
}

// Routes returns the HTTP handler with all endpoints.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /images", s.uploadImage)
	mux.HandleFunc("GET /images", s.listImages)
	mux.HandleFunc("GET /images/{id}/metadata", s.getMetadata)
	mux.HandleFunc("GET /images/{id}", s.getImage)
	mux.HandleFunc("DELETE /images/{id}", s.deleteImage)
	mux.HandleFunc("GET /cache/stats", s.directoryCacheStats)
	mux.HandleFunc("GET /photo-cache/stats", s.photoCacheStats)
	return mux
}

// ---------- small helpers ----------

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"detail": message})
}

// newID returns a random 128-bit id written as 32 hexadecimal characters.
func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// ---------- the JSON file ----------

// readFile reads all metadata. Callers must hold fileMu.
func (s *Server) readFile() (map[string]Metadata, error) {
	all := make(map[string]Metadata)
	data, err := os.ReadFile(s.metadataFile)
	if errors.Is(err, os.ErrNotExist) {
		return all, nil // no file yet = no images yet
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	return all, nil
}

// writeFile saves all metadata. It writes a temporary file first and then renames it,
// so a crash can never leave a half-written JSON file. Callers must hold fileMu.
func (s *Server) writeFile(all map[string]Metadata) error {
	if err := os.MkdirAll(filepath.Dir(s.metadataFile), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	tempFile := s.metadataFile + ".tmp"
	if err := os.WriteFile(tempFile, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tempFile, s.metadataFile)
}

// loadAll reads all metadata from the file.
func (s *Server) loadAll() (map[string]Metadata, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	return s.readFile()
}

// modify reads the file, lets change() edit the data, and saves it again.
func (s *Server) modify(change func(all map[string]Metadata)) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	all, err := s.readFile()
	if err != nil {
		return err
	}
	change(all)
	return s.writeFile(all)
}

// ---------- talking to the Photo Service ----------

type photoReply struct {
	status int
	header http.Header
	body   []byte
}

// callPhoto sends one HTTP request to the Photo Service.
func (s *Server) callPhoto(method, path string, body []byte) (*photoReply, error) {
	req, err := http.NewRequest(method, s.photoURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return &photoReply{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

// photoFailed answers the client when the Photo Service could not be reached:
// 504 if it did not answer in time, 502 for every other communication error.
func photoFailed(w http.ResponseWriter, err error) {
	log.Printf("photo service error: %v", err)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		writeError(w, http.StatusGatewayTimeout, "Photo service timed out")
		return
	}
	writeError(w, http.StatusBadGateway, "Photo service is unreachable")
}

// ---------- metadata lookup with cache ----------

// findMetadata looks in the cache first, then in the JSON file.
// The second result is "HIT" or "MISS". On a problem it sends the error answer itself
// and returns ok = false.
func (s *Server) findMetadata(w http.ResponseWriter, id string) (meta Metadata, cacheStatus string, ok bool) {
	if !idPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Invalid image id")
		return Metadata{}, "", false
	}
	if meta, hit := s.cache.Get(id); hit {
		return meta, "HIT", true
	}
	all, err := s.loadAll()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the metadata file")
		return Metadata{}, "", false
	}
	meta, found := all[id]
	if !found {
		writeError(w, http.StatusNotFound, "Image not found")
		return Metadata{}, "", false
	}
	s.cache.Put(id, meta)
	return meta, "MISS", true
}

// ---------- endpoints ----------

// uploadImage: POST /images?filename=x.png  (the body is the raw image)
func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request) {
	contentType := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if !strings.HasPrefix(contentType, "image/") {
		writeError(w, http.StatusBadRequest, "Only image uploads are allowed")
		return
	}

	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxImageSize))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "Image is larger than 5 MB")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "Could not read the request body")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "Empty file")
		return
	}

	filename := r.URL.Query().Get("filename")
	if filename == "" {
		filename = "unnamed"
	}

	// 1. store the bytes in the Photo Service
	id := newID()
	reply, err := s.callPhoto(http.MethodPut, "/photos/"+id, data)
	if err != nil {
		photoFailed(w, err)
		return
	}
	if reply.status != http.StatusCreated {
		writeError(w, http.StatusBadGateway, "Photo service could not store the image")
		return
	}

	// 2. only now save the metadata (so metadata never points to a missing image)
	meta := Metadata{
		ID:          id,
		Filename:    filename,
		ContentType: contentType,
		Size:        len(data),
		UploadedAt:  time.Now().UTC().Format(timeFormat),
	}
	err = s.modify(func(all map[string]Metadata) { all[id] = meta })
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the metadata")
		return
	}
	writeJSON(w, http.StatusCreated, meta)
}

// listImages: GET /images
func (s *Server) listImages(w http.ResponseWriter, r *http.Request) {
	all, err := s.loadAll()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the metadata file")
		return
	}
	images := make([]Metadata, 0, len(all)) // an empty list must be [] and not null
	for _, meta := range all {
		images = append(images, meta)
	}
	sort.Slice(images, func(i, j int) bool { return images[i].UploadedAt < images[j].UploadedAt })
	writeJSON(w, http.StatusOK, images)
}

// getMetadata: GET /images/{id}/metadata
func (s *Server) getMetadata(w http.ResponseWriter, r *http.Request) {
	meta, cacheStatus, ok := s.findMetadata(w, r.PathValue("id"))
	if !ok {
		return
	}
	w.Header().Set("X-Directory-Cache", cacheStatus)
	writeJSON(w, http.StatusOK, meta)
}

// getImage: GET /images/{id}
func (s *Server) getImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	meta, cacheStatus, ok := s.findMetadata(w, id)
	if !ok {
		return
	}

	reply, err := s.callPhoto(http.MethodGet, "/photos/"+id, nil)
	if err != nil {
		photoFailed(w, err)
		return
	}
	if reply.status == http.StatusNotFound {
		writeError(w, http.StatusNotFound, "Image file not found in photo service")
		return
	}
	if reply.status != http.StatusOK {
		writeError(w, http.StatusBadGateway, "Photo service error")
		return
	}

	photoCacheStatus := reply.header.Get("X-Photo-Cache")
	if photoCacheStatus == "" {
		photoCacheStatus = "UNKNOWN"
	}
	w.Header().Set("Content-Type", meta.ContentType)
	w.Header().Set("X-Directory-Cache", cacheStatus)
	w.Header().Set("X-Photo-Cache", photoCacheStatus)
	w.Write(reply.body)
}

// deleteImage: DELETE /images/{id}
func (s *Server) deleteImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idPattern.MatchString(id) {
		writeError(w, http.StatusBadRequest, "Invalid image id")
		return
	}
	all, err := s.loadAll()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read the metadata file")
		return
	}
	if _, found := all[id]; !found {
		writeError(w, http.StatusNotFound, "Image not found")
		return
	}

	// Delete the file first. If the Photo Service is down we stop here and keep the
	// metadata, so the user can simply try again later.
	reply, err := s.callPhoto(http.MethodDelete, "/photos/"+id, nil)
	if err != nil {
		photoFailed(w, err)
		return
	}
	if reply.status != http.StatusOK && reply.status != http.StatusNotFound {
		writeError(w, http.StatusBadGateway, "Photo service error")
		return
	}

	err = s.modify(func(all map[string]Metadata) { delete(all, id) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not save the metadata")
		return
	}
	s.cache.Delete(id) // invalidate the directory cache
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

// directoryCacheStats: GET /cache/stats
func (s *Server) directoryCacheStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cache.Stats())
}

// photoCacheStats: GET /photo-cache/stats (asks the Photo Service for its statistics)
func (s *Server) photoCacheStats(w http.ResponseWriter, r *http.Request) {
	reply, err := s.callPhoto(http.MethodGet, "/cache/stats", nil)
	if err != nil {
		photoFailed(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(reply.status)
	w.Write(reply.body)
}
