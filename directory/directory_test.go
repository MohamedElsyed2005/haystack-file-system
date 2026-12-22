package directory_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"haystack/cache"
	"haystack/directory"
	"haystack/photo"
)

var (
	testImage = []byte("\x89PNG fake image bytes")
	fakeID    = strings.Repeat("0", 32)
)

type reply struct {
	status int
	header http.Header
	body   []byte
}

// send makes one HTTP request and returns the answer.
func send(t *testing.T, method, url, contentType string, body []byte) reply {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{resp.StatusCode, resp.Header, data}
}

// system is a complete test setup: a photo service and a directory service that talks to it.
// Both caches have a capacity of 3.
type system struct {
	directoryURL string
	photoURL     string
	metadataFile string
}

func newSystem(t *testing.T) *system {
	t.Helper()
	photoServer := httptest.NewServer(photo.NewServer(t.TempDir(), 3).Routes())
	t.Cleanup(photoServer.Close)

	metadataFile := filepath.Join(t.TempDir(), "metadata.json")
	directoryServer := httptest.NewServer(directory.NewServer(metadataFile, photoServer.URL, 3).Routes())
	t.Cleanup(directoryServer.Close)

	return &system{directoryServer.URL, photoServer.URL, metadataFile}
}

// restart starts a NEW directory service (empty cache) that uses the same metadata file.
// photoURL says which photo service it should talk to.
func (s *system) restart(t *testing.T, photoURL string) string {
	t.Helper()
	server := httptest.NewServer(directory.NewServer(s.metadataFile, photoURL, 3).Routes())
	t.Cleanup(server.Close)
	return server.URL
}

func upload(t *testing.T, baseURL string, data []byte, filename, contentType string) reply {
	t.Helper()
	return send(t, "POST", baseURL+"/images?filename="+filename, contentType, data)
}

// uploadOK uploads a normal image and returns its id.
func uploadOK(t *testing.T, baseURL, filename string) string {
	t.Helper()
	r := upload(t, baseURL, testImage, filename, "image/png")
	if r.status != 201 {
		t.Fatalf("upload: expected 201, got %d (%s)", r.status, r.body)
	}
	var meta directory.Metadata
	if err := json.Unmarshal(r.body, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.ID
}

func getStats(t *testing.T, url string) cache.Stats {
	t.Helper()
	var stats cache.Stats
	if err := json.Unmarshal(send(t, "GET", url, "", nil).body, &stats); err != nil {
		t.Fatal(err)
	}
	return stats
}

// ---------- upload / retrieve / list / delete ----------

func TestUploadReturnsMetadata(t *testing.T) {
	sys := newSystem(t)
	r := upload(t, sys.directoryURL, testImage, "cat.png", "image/png")
	if r.status != 201 {
		t.Fatalf("expected 201, got %d", r.status)
	}
	var meta directory.Metadata
	json.Unmarshal(r.body, &meta)
	if len(meta.ID) != 32 || meta.Filename != "cat.png" || meta.Size != len(testImage) {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
}

func TestEachUploadGetsAUniqueID(t *testing.T) {
	sys := newSystem(t)
	first := uploadOK(t, sys.directoryURL, "a.png")
	second := uploadOK(t, sys.directoryURL, "b.png")
	if first == second {
		t.Fatal("ids must be unique")
	}
}

func TestRetrieveReturnsSameBytes(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	r := send(t, "GET", sys.directoryURL+"/images/"+id, "", nil)
	if r.status != 200 || !bytes.Equal(r.body, testImage) {
		t.Fatalf("expected 200 and the same bytes, got %d", r.status)
	}
	if r.header.Get("Content-Type") != "image/png" {
		t.Fatalf("wrong content type: %s", r.header.Get("Content-Type"))
	}
}

func TestListImages(t *testing.T) {
	sys := newSystem(t)
	empty := send(t, "GET", sys.directoryURL+"/images", "", nil)
	if strings.TrimSpace(string(empty.body)) != "[]" {
		t.Fatalf("expected an empty list, got %s", empty.body)
	}

	uploadOK(t, sys.directoryURL, "a.png")
	uploadOK(t, sys.directoryURL, "b.png")
	var images []directory.Metadata
	json.Unmarshal(send(t, "GET", sys.directoryURL+"/images", "", nil).body, &images)
	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}
	names := images[0].Filename + images[1].Filename
	if names != "a.pngb.png" && names != "b.pnga.png" {
		t.Fatalf("unexpected names: %s", names)
	}
}

func TestDeleteRemovesImageAndMetadata(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")

	if r := send(t, "DELETE", sys.directoryURL+"/images/"+id, "", nil); r.status != 200 {
		t.Fatalf("delete: expected 200, got %d", r.status)
	}
	if r := send(t, "GET", sys.directoryURL+"/images/"+id, "", nil); r.status != 404 {
		t.Fatalf("get after delete: expected 404, got %d", r.status)
	}
	if r := send(t, "GET", sys.directoryURL+"/images", "", nil); strings.TrimSpace(string(r.body)) != "[]" {
		t.Fatalf("list should be empty, got %s", r.body)
	}
	// the file must be gone from the photo service too
	if r := send(t, "GET", sys.photoURL+"/photos/"+id, "", nil); r.status != 404 {
		t.Fatalf("photo service should answer 404, got %d", r.status)
	}
}

// ---------- metadata persistence ----------

func TestMetadataIsSavedInJSONFile(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")

	data, err := os.ReadFile(sys.metadataFile)
	if err != nil {
		t.Fatal(err)
	}
	saved := map[string]directory.Metadata{}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if saved[id].Filename != "cat.png" {
		t.Fatalf("metadata not found in the file: %s", data)
	}
}

func TestMetadataSurvivesRestart(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")

	newDirectoryURL := sys.restart(t, sys.photoURL) // new service, empty cache
	r := send(t, "GET", newDirectoryURL+"/images/"+id, "", nil)
	if r.status != 200 || !bytes.Equal(r.body, testImage) {
		t.Fatalf("image should still be available after a restart, got %d", r.status)
	}
}

// ---------- caches ----------

func TestDirectoryCacheMissThenHit(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	first := send(t, "GET", sys.directoryURL+"/images/"+id+"/metadata", "", nil)
	second := send(t, "GET", sys.directoryURL+"/images/"+id+"/metadata", "", nil)
	if first.header.Get("X-Directory-Cache") != "MISS" {
		t.Fatal("first lookup should be a MISS")
	}
	if second.header.Get("X-Directory-Cache") != "HIT" {
		t.Fatal("second lookup should be a HIT")
	}
}

func TestPhotoCacheMissThenHit(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	first := send(t, "GET", sys.directoryURL+"/images/"+id, "", nil)
	second := send(t, "GET", sys.directoryURL+"/images/"+id, "", nil)
	if first.header.Get("X-Photo-Cache") != "MISS" {
		t.Fatal("first read should be a MISS")
	}
	if second.header.Get("X-Photo-Cache") != "HIT" {
		t.Fatal("second read should be a HIT")
	}
}

func TestDeleteInvalidatesBothCaches(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	send(t, "GET", sys.directoryURL+"/images/"+id, "", nil) // fills both caches

	if getStats(t, sys.directoryURL+"/cache/stats").Size != 1 {
		t.Fatal("directory cache should hold 1 entry")
	}
	if getStats(t, sys.photoURL+"/cache/stats").Size != 1 {
		t.Fatal("photo cache should hold 1 entry")
	}

	send(t, "DELETE", sys.directoryURL+"/images/"+id, "", nil)

	if getStats(t, sys.directoryURL+"/cache/stats").Size != 0 {
		t.Fatal("directory cache should be empty after delete")
	}
	if getStats(t, sys.photoURL+"/cache/stats").Size != 0 {
		t.Fatal("photo cache should be empty after delete")
	}
}

func TestPhotoCacheEvictsWhenFull(t *testing.T) {
	sys := newSystem(t)
	var ids []string
	for i := 0; i < 4; i++ { // the photo cache holds only 3 images
		ids = append(ids, uploadOK(t, sys.directoryURL, "cat.png"))
	}
	for _, id := range ids {
		send(t, "GET", sys.directoryURL+"/images/"+id, "", nil)
	}
	stats := getStats(t, sys.photoURL+"/cache/stats")
	if stats.Size != 3 || stats.Evictions != 1 {
		t.Fatalf("unexpected photo cache stats: %+v", stats)
	}
}

func TestPhotoCacheStatsThroughDirectory(t *testing.T) {
	sys := newSystem(t)
	if getStats(t, sys.directoryURL+"/photo-cache/stats").Capacity != 3 {
		t.Fatal("expected the photo cache capacity (3) through the directory service")
	}
}

// ---------- errors ----------

func TestMissingImageReturns404(t *testing.T) {
	sys := newSystem(t)
	for _, url := range []string{"/images/" + fakeID, "/images/" + fakeID + "/metadata"} {
		if r := send(t, "GET", sys.directoryURL+url, "", nil); r.status != 404 {
			t.Fatalf("GET %s: expected 404, got %d", url, r.status)
		}
	}
	if r := send(t, "DELETE", sys.directoryURL+"/images/"+fakeID, "", nil); r.status != 404 {
		t.Fatalf("DELETE: expected 404, got %d", r.status)
	}
}

func TestInvalidIDReturns400(t *testing.T) {
	sys := newSystem(t)
	if r := send(t, "GET", sys.directoryURL+"/images/not-a-valid-id", "", nil); r.status != 400 {
		t.Fatalf("GET: expected 400, got %d", r.status)
	}
	if r := send(t, "DELETE", sys.directoryURL+"/images/not-a-valid-id", "", nil); r.status != 400 {
		t.Fatalf("DELETE: expected 400, got %d", r.status)
	}
}

func TestNonImageUploadIsRejected(t *testing.T) {
	sys := newSystem(t)
	if r := upload(t, sys.directoryURL, []byte("hello"), "a.txt", "text/plain"); r.status != 400 {
		t.Fatalf("expected 400, got %d", r.status)
	}
}

func TestEmptyUploadIsRejected(t *testing.T) {
	sys := newSystem(t)
	if r := upload(t, sys.directoryURL, nil, "a.png", "image/png"); r.status != 400 {
		t.Fatalf("expected 400, got %d", r.status)
	}
}

func TestTooLargeUploadIsRejected(t *testing.T) {
	sys := newSystem(t)
	big := bytes.Repeat([]byte("x"), directory.MaxImageSize+1)
	if r := upload(t, sys.directoryURL, big, "big.png", "image/png"); r.status != 413 {
		t.Fatalf("expected 413, got %d", r.status)
	}
}

// ---------- communication failures ----------
// Nothing listens on port 9, so a directory service pointed there cannot reach a photo service.

const deadPhotoService = "http://127.0.0.1:9"

// A dead service gives 502 (connection refused) or 504 (no answer within the 3 second timeout).
// Which one depends on the operating system, so the tests accept both.
func isGatewayError(status int) bool {
	return status == 502 || status == 504
}

func TestUploadFailsCleanlyWhenPhotoServiceIsDown(t *testing.T) {
	sys := newSystem(t)
	brokenURL := sys.restart(t, deadPhotoService)
	if r := upload(t, brokenURL, testImage, "cat.png", "image/png"); !isGatewayError(r.status) {
		t.Fatalf("expected 502 or 504, got %d", r.status)
	}
	if r := send(t, "GET", brokenURL+"/images", "", nil); strings.TrimSpace(string(r.body)) != "[]" {
		t.Fatalf("no metadata should have been saved, got %s", r.body)
	}
}

func TestGetFailsCleanlyWhenPhotoServiceIsDown(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	brokenURL := sys.restart(t, deadPhotoService)
	if r := send(t, "GET", brokenURL+"/images/"+id, "", nil); !isGatewayError(r.status) {
		t.Fatalf("expected 502 or 504, got %d", r.status)
	}
}

func TestDeleteKeepsMetadataWhenPhotoServiceIsDown(t *testing.T) {
	sys := newSystem(t)
	id := uploadOK(t, sys.directoryURL, "cat.png")
	brokenURL := sys.restart(t, deadPhotoService)
	if r := send(t, "DELETE", brokenURL+"/images/"+id, "", nil); !isGatewayError(r.status) {
		t.Fatalf("expected 502 or 504, got %d", r.status)
	}
	var images []directory.Metadata
	json.Unmarshal(send(t, "GET", brokenURL+"/images", "", nil).body, &images)
	if len(images) != 1 {
		t.Fatal("the metadata must still be there so the delete can be retried")
	}
}
