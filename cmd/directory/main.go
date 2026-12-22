// Directory Service: run this on Computer A.
package main

import (
	"log"
	"net/http"
	"os"
	"strconv"

	"haystack/directory"
)

// getenv returns the environment variable, or the default if it is not set.
func getenv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	metadataFile := getenv("METADATA_FILE", "data/metadata.json")
	photoURL := getenv("PHOTO_SERVICE_URL", "http://127.0.0.1:8002") // address of Computer B
	addr := getenv("DIRECTORY_ADDR", "127.0.0.1:8001")               // only NGINX needs to reach it
	capacity, err := strconv.Atoi(getenv("DIRECTORY_CACHE_CAPACITY", "50"))
	if err != nil {
		log.Fatal("DIRECTORY_CACHE_CAPACITY must be a number")
	}

	server := directory.NewServer(metadataFile, photoURL, capacity)
	log.Printf("Directory service listening on %s (photo service: %s, cache capacity %d)", addr, photoURL, capacity)
	log.Fatal(http.ListenAndServe(addr, server.Routes()))
}
