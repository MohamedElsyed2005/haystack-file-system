"""
A very small in-memory cache: a dictionary protected by a lock.
When the cache is full, the least recently used entry is removed.
"""

import threading
from collections import OrderedDict

class Cache:
    def __init__(self, capacity=50):
        if capacity < 1:
            raise ValueError("capacity must be at least 1")
        self.capacity = capacity
        self.items = OrderedDict()   # key -> value (oldest first)
        self.lock = threading.Lock()
        self.hits = 0
        self.misses = 0
        self.evictions = 0

    def get(self, key):
        """Return the cached value, or None if the key is not cached."""
        with self.lock:
            if key in self.items:
                self.items.move_to_end(key)   # mark as recently used
                self.hits += 1
                return self.items[key]
            self.misses += 1
            return None

    def put(self, key, value):
        """Add a value. If the cache is full, evict the least recently used one."""
        with self.lock:
            self.items[key] = value
            self.items.move_to_end(key)
            if len(self.items) > self.capacity:
                self.items.popitem(last=False)   # remove the oldest entry
                self.evictions += 1

    def delete(self, key):
        """Invalidate one entry (does nothing if it is not cached)."""
        with self.lock:
            self.items.pop(key, None)

    def stats(self):
        with self.lock:
            return {
                "size": len(self.items),
                "capacity": self.capacity,
                "hits": self.hits,
                "misses": self.misses,
                "evictions": self.evictions,
            }