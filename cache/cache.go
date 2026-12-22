// Package cache is a small in-memory cache: a map protected by a mutex.
// When the cache is full, the least recently used entry is removed.
//
// Both services use this package, but each service creates its OWN cache
// object (in its own process, on its own computer), so the caches are independent.
package cache

import (
	"container/list"
	"sync"
)

// Stats is what the /cache/stats endpoints return.
type Stats struct {
	Size      int `json:"size"`
	Capacity  int `json:"capacity"`
	Hits      int `json:"hits"`
	Misses    int `json:"misses"`
	Evictions int `json:"evictions"`
}

type entry[V any] struct {
	key   string
	value V
}

// Cache stores values of type V (metadata in the directory, bytes in the photo service).
type Cache[V any] struct {
	mu        sync.Mutex               // protects everything below
	capacity  int                      // maximum number of entries
	items     map[string]*list.Element // key -> position in the list
	order     *list.List               // front = most recently used, back = least recently used
	hits      int
	misses    int
	evictions int
}

// New creates an empty cache that holds at most capacity entries.
func New[V any](capacity int) *Cache[V] {
	if capacity < 1 {
		capacity = 1
	}
	return &Cache[V]{
		capacity: capacity,
		items:    make(map[string]*list.Element),
		order:    list.New(),
	}
}

// Get returns the cached value and true (a hit), or false (a miss).
func (c *Cache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if element, found := c.items[key]; found {
		c.order.MoveToFront(element) // it was just used
		c.hits++
		return element.Value.(*entry[V]).value, true
	}
	c.misses++
	var zero V
	return zero, false
}

// Put adds a value. If the cache is full, the least recently used entry is evicted.
func (c *Cache[V]) Put(key string, value V) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if element, found := c.items[key]; found { // already cached: just update it
		element.Value.(*entry[V]).value = value
		c.order.MoveToFront(element)
		return
	}
	c.items[key] = c.order.PushFront(&entry[V]{key: key, value: value})

	if c.order.Len() > c.capacity {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*entry[V]).key)
		c.evictions++
	}
}

// Delete invalidates one entry. It does nothing if the key is not cached.
func (c *Cache[V]) Delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if element, found := c.items[key]; found {
		c.order.Remove(element)
		delete(c.items, key)
	}
}

// Stats returns the current counters.
func (c *Cache[V]) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return Stats{
		Size:      c.order.Len(),
		Capacity:  c.capacity,
		Hits:      c.hits,
		Misses:    c.misses,
		Evictions: c.evictions,
	}
}
