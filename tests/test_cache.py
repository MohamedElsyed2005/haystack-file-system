from directory_service.cache import Cache as DirectoryCache
from photo_service.cache import Cache as PhotoCache


def check_hits_and_misses(Cache):
    cache = Cache(2)
    assert cache.get("a") is None            # miss
    cache.put("a", 1)
    assert cache.get("a") == 1               # hit
    stats = cache.stats()
    assert stats["hits"] == 1 and stats["misses"] == 1 and stats["size"] == 1


def check_eviction(Cache):
    cache = Cache(2)
    cache.put("a", 1)
    cache.put("b", 2)
    cache.get("a")            # "a" is now more recently used than "b"
    cache.put("c", 3)         # cache is full: "b" must be evicted
    assert cache.get("b") is None
    assert cache.get("a") == 1 and cache.get("c") == 3
    assert cache.stats()["evictions"] == 1
    assert cache.stats()["size"] == 2


def check_delete(Cache):
    cache = Cache(2)
    cache.put("a", 1)
    cache.delete("a")
    assert cache.get("a") is None
    cache.delete("not-there")   # must not fail


def test_directory_cache_hits_and_misses():
    check_hits_and_misses(DirectoryCache)


def test_photo_cache_hits_and_misses():
    check_hits_and_misses(PhotoCache)


def test_directory_cache_eviction():
    check_eviction(DirectoryCache)


def test_photo_cache_eviction():
    check_eviction(PhotoCache)


def test_cache_delete():
    check_delete(DirectoryCache)
    check_delete(PhotoCache)


def test_two_caches_are_independent():
    directory_cache = DirectoryCache(2)
    photo_cache = PhotoCache(2)
    directory_cache.put("a", 1)
    assert photo_cache.get("a") is None
    assert photo_cache.stats()["size"] == 0
