package cache

import "testing"

func TestHitsAndMisses(t *testing.T) {
	c := New[int](2)
	if _, found := c.Get("a"); found {
		t.Fatal("expected a miss for an empty cache")
	}
	c.Put("a", 1)
	if value, found := c.Get("a"); !found || value != 1 {
		t.Fatal("expected a hit with value 1")
	}
	stats := c.Stats()
	if stats.Hits != 1 || stats.Misses != 1 || stats.Size != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestEvictsLeastRecentlyUsed(t *testing.T) {
	c := New[int](2)
	c.Put("a", 1)
	c.Put("b", 2)
	c.Get("a")    // "a" is now more recently used than "b"
	c.Put("c", 3) // the cache is full: "b" must be evicted

	if _, found := c.Get("b"); found {
		t.Fatal("b should have been evicted")
	}
	if _, found := c.Get("a"); !found {
		t.Fatal("a should still be cached")
	}
	if _, found := c.Get("c"); !found {
		t.Fatal("c should still be cached")
	}
	stats := c.Stats()
	if stats.Evictions != 1 || stats.Size != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestDelete(t *testing.T) {
	c := New[int](2)
	c.Put("a", 1)
	c.Delete("a")
	if _, found := c.Get("a"); found {
		t.Fatal("a should have been deleted")
	}
	c.Delete("not-there") // must not fail
	if c.Stats().Size != 0 {
		t.Fatal("cache should be empty")
	}
}

func TestPutUpdatesExistingKey(t *testing.T) {
	c := New[int](2)
	c.Put("a", 1)
	c.Put("a", 5)
	if value, _ := c.Get("a"); value != 5 {
		t.Fatalf("expected 5, got %d", value)
	}
	if c.Stats().Size != 1 {
		t.Fatal("size should still be 1")
	}
}

func TestTwoCachesAreIndependent(t *testing.T) {
	directoryCache := New[string](2)
	photoCache := New[[]byte](2)
	directoryCache.Put("a", "metadata")
	if _, found := photoCache.Get("a"); found {
		t.Fatal("the photo cache must not see the directory cache")
	}
	if photoCache.Stats().Size != 0 {
		t.Fatal("the photo cache should be empty")
	}
}
