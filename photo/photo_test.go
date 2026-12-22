package photo_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"haystack/cache"
	"haystack/photo"
)

var fakeID = strings.Repeat("0", 32)

type reply struct {
	status int
	header http.Header
	body   []byte
}

// send makes one HTTP request and returns the answer.
func send(t *testing.T, method, url string, body []byte) reply {
	t.Helper()
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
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

// newPhotoService starts a photo service with a cache of 3 entries in a temporary folder.
func newPhotoService(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(photo.NewServer(t.TempDir(), 3).Routes())
	t.Cleanup(server.Close)
	return server
}

func TestSaveGetAndDelete(t *testing.T) {
	server := newPhotoService(t)
	url := server.URL + "/photos/" + fakeID
	image := []byte("some image bytes")

	if r := send(t, "PUT", url, image); r.status != 201 {
		t.Fatalf("save: expected 201, got %d", r.status)
	}
	if r := send(t, "GET", url, nil); r.status != 200 || !bytes.Equal(r.body, image) {
		t.Fatal("get: expected the same bytes back")
	}
	if r := send(t, "DELETE", url, nil); r.status != 200 {
		t.Fatalf("delete: expected 200, got %d", r.status)
	}
	if r := send(t, "GET", url, nil); r.status != 404 {
		t.Fatalf("get after delete: expected 404, got %d", r.status)
	}
}

func TestCacheMissThenHit(t *testing.T) {
	server := newPhotoService(t)
	url := server.URL + "/photos/" + fakeID
	send(t, "PUT", url, []byte("data"))

	first := send(t, "GET", url, nil)
	second := send(t, "GET", url, nil)
	if first.header.Get("X-Photo-Cache") != "MISS" {
		t.Fatal("first read should be a MISS")
	}
	if second.header.Get("X-Photo-Cache") != "HIT" {
		t.Fatal("second read should be a HIT")
	}
}

func TestDeleteInvalidatesCache(t *testing.T) {
	server := newPhotoService(t)
	url := server.URL + "/photos/" + fakeID
	send(t, "PUT", url, []byte("data"))
	send(t, "GET", url, nil) // now cached

	send(t, "DELETE", url, nil)

	var stats cache.Stats
	json.Unmarshal(send(t, "GET", server.URL+"/cache/stats", nil).body, &stats)
	if stats.Size != 0 {
		t.Fatalf("cache should be empty after delete, size is %d", stats.Size)
	}
}

func TestBadRequests(t *testing.T) {
	server := newPhotoService(t)
	if r := send(t, "GET", server.URL+"/photos/bad-id", nil); r.status != 400 {
		t.Fatalf("invalid id: expected 400, got %d", r.status)
	}
	if r := send(t, "GET", server.URL+"/photos/"+fakeID, nil); r.status != 404 {
		t.Fatalf("missing photo: expected 404, got %d", r.status)
	}
	if r := send(t, "PUT", server.URL+"/photos/"+fakeID, nil); r.status != 400 {
		t.Fatalf("empty photo: expected 400, got %d", r.status)
	}
	if r := send(t, "DELETE", server.URL+"/photos/"+fakeID, nil); r.status != 404 {
		t.Fatalf("delete missing: expected 404, got %d", r.status)
	}
}
