// Photo Storage Service: run this on Computer B.
package main

import (
	"log"
	"net/http"
	"os"
	"strconv"

	"haystack/photo"
)

// getenv returns the environment variable, or the default if it is not set.
func getenv(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func main() {
	dir := getenv("PHOTO_DIR", "data/photos")
	addr := getenv("PHOTO_ADDR", "0.0.0.0:8002") // 0.0.0.0 = reachable from other computers
	capacity, err := strconv.Atoi(getenv("PHOTO_CACHE_CAPACITY", "20"))
	if err != nil {
		log.Fatal("PHOTO_CACHE_CAPACITY must be a number")
	}

	server := photo.NewServer(dir, capacity)
	log.Printf("Photo service listening on %s (photos in %s, cache capacity %d)", addr, dir, capacity)
	log.Fatal(http.ListenAndServe(addr, server.Routes()))
}
