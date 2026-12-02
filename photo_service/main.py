"""Photo Storage Service (runs on Computer B).

Stores the real image files on disk and keeps its own in-memory cache.
It knows nothing about metadata: it only maps an image id to bytes.
"""
import os
import re

from fastapi import FastAPI, HTTPException, Request, Response
from starlette.concurrency import run_in_threadpool

from photo_service.cache import Cache

PHOTO_DIR = os.environ.get("PHOTO_DIR", "data/photos")
CACHE_CAPACITY = int(os.environ.get("PHOTO_CACHE_CAPACITY", "20"))

app = FastAPI(title="Photo Storage Service")
cache = Cache(CACHE_CAPACITY)

ID_PATTERN = re.compile(r"^[0-9a-f]{32}$")   # ids are uuid4 hex strings


def photo_path(photo_id):
    """Return the file path for an id. Rejecting odd ids also blocks path tricks like '../'."""
    if not ID_PATTERN.match(photo_id):
        raise HTTPException(status_code=400, detail="Invalid photo id")
    return os.path.join(PHOTO_DIR, photo_id)


def write_file(path, data):
    os.makedirs(PHOTO_DIR, exist_ok=True)
    with open(path, "wb") as f:
        f.write(data)


@app.put("/photos/{photo_id}", status_code=201)
async def save_photo(photo_id: str, request: Request):
    path = photo_path(photo_id)
    data = await request.body()
    if len(data) == 0:
        raise HTTPException(status_code=400, detail="Empty photo")
    await run_in_threadpool(write_file, path, data)
    cache.delete(photo_id)   # never keep an old copy of this id
    return {"id": photo_id, "size": len(data)}


@app.get("/photos/{photo_id}")
def get_photo(photo_id: str):
    path = photo_path(photo_id)
    data = cache.get(photo_id)
    status = "HIT"
    if data is None:                       # cache miss: read from disk
        status = "MISS"
        if not os.path.isfile(path):
            raise HTTPException(status_code=404, detail="Photo not found")
        with open(path, "rb") as f:
            data = f.read()
        cache.put(photo_id, data)
    return Response(content=data, media_type="application/octet-stream",
                    headers={"X-Photo-Cache": status})


@app.delete("/photos/{photo_id}")
def delete_photo(photo_id: str):
    path = photo_path(photo_id)
    found = os.path.isfile(path)
    if found:
        os.remove(path)
    cache.delete(photo_id)                 # invalidate the cache either way
    if not found:
        raise HTTPException(status_code=404, detail="Photo not found")
    return {"deleted": photo_id}


@app.get("/cache/stats")
def cache_stats():
    return cache.stats()
