"""
Directory Service

- keeps Json (metadata) for all images with an memory cache
- talks to the photo storage service over http request to (store, fetch and delete img)
"""
import os 
import json 
import re 
import threading
import uuid
import httpx 

from datetime import datetime, timezone
from fastapi import FastAPI, HTTPException, Request, Response
from starlette.concurrency import run_in_threadpool
from directory_service.cache import Cache

METADATA_FILE = os.environ.get("METADATA_FILE", "data/metadata.json")
PHOTO_SERVICE_URL = os.environ.get("PHOTO_SERVICE_URL", "http://127.0.0.1:8002")
CACHE_CAPACITY = int(os.environ.get("DIRECTORY_CACHE_CAPACITY", "50"))
MAX_IMAGE_SIZE = 5 * 1024 * 1024   # 5 MB

app = FastAPI(title="Directory Service")
cache = Cache(CACHE_CAPACITY)
photo_client = httpx.Client(base_url=PHOTO_SERVICE_URL, timeout=3)   # 3 second timeout
file_lock = threading.Lock()   # protect read-modify-write -> JSON 

ID_PATTERN = re.compile(r"^[0-9a-f]{32}$")

# json helper functions
# return all metadata as a dict.
def read_metadata():
    if not os.path.isfile(METADATA_FILE):
        return {}
    with open(METADATA_FILE, "r", encoding="utf-8") as f:
        return json.load(f)


def write_metadata(all_metadata):
    folder = os.path.dirname(METADATA_FILE)
    if folder:
        os.makedirs(folder, exist_ok=True)
    temp_file = METADATA_FILE + ".tmp"
    with open(temp_file, "w", encoding="utf-8") as f:
        json.dump(all_metadata, f, indent=2)
    os.replace(temp_file, METADATA_FILE)   # replace the file in one step


# other helpers 
def check_id(image_id):
    if not ID_PATTERN.match(image_id):
        raise HTTPException(status_code=400, detail="Invalid image id")

# making http requests to the photo service. If the photo service is down, we return a 502 error.
def call_photo_service(method, path, **kwargs):
    try:
        return photo_client.request(method, path, **kwargs)
    except httpx.TimeoutException:
        raise HTTPException(status_code=504, detail="Photo service timed out")
    except httpx.RequestError:
        raise HTTPException(status_code=502, detail="Photo service is unreachable")


def find_metadata(image_id):
    """Look in the cache first, then in the JSON file. Returns (metadata, 'HIT' or 'MISS')."""
    check_id(image_id)
    meta = cache.get(image_id)
    if meta is not None:
        return meta, "HIT"
    meta = read_metadata().get(image_id)
    if meta is None:
        raise HTTPException(status_code=404, detail="Image not found")
    cache.put(image_id, meta)
    return meta, "MISS"


def store_image(data, filename, content_type):
    image_id = uuid.uuid4().hex
    response = call_photo_service("PUT", f"/photos/{image_id}", content=data)
    if response.status_code != 201:
        raise HTTPException(status_code=502, detail="Photo service could not store the image")
    meta = {
        "id": image_id,
        "filename": filename,
        "content_type": content_type,
        "size": len(data),
        "uploaded_at": datetime.now(timezone.utc).isoformat(),
    }
    with file_lock:
        all_metadata = read_metadata()
        all_metadata[image_id] = meta
        write_metadata(all_metadata)
    return meta


# API endpoints
# Upload image
# request body -> raw image.
# filename -> query parameter.
@app.post("/images", status_code=201)
async def upload_image(request: Request, filename: str = "unnamed"):
    content_type = request.headers.get("content-type", "").split(";")[0].strip()
    if not content_type.startswith("image/"):
        raise HTTPException(status_code=400, detail="Only image uploads are allowed")
    data = await request.body()
    if len(data) == 0:
        raise HTTPException(status_code=400, detail="Empty file")
    if len(data) > MAX_IMAGE_SIZE:
        raise HTTPException(status_code=413, detail="Image size is larger than 5 MB")
    return await run_in_threadpool(store_image, data, filename, content_type)


@app.get("/images")
def list_images():
    images = list(read_metadata().values())
    images.sort(key=lambda m: m["uploaded_at"])
    return images


@app.get("/images/{image_id}/metadata")
def get_metadata(image_id: str, response: Response):
    meta, status = find_metadata(image_id)
    response.headers["X-Directory-Cache"] = status
    return meta


@app.get("/images/{image_id}")
def get_image(image_id: str):
    meta, directory_status = find_metadata(image_id)
    photo = call_photo_service("GET", f"/photos/{image_id}")
    if photo.status_code == 404:
        raise HTTPException(status_code=404, detail="Image file not found in photo service")
    if photo.status_code != 200:
        raise HTTPException(status_code=502, detail="Photo service error")
    return Response(content=photo.content, media_type=meta["content_type"], headers={
        "X-Directory-Cache": directory_status,
        "X-Photo-Cache": photo.headers.get("X-Photo-Cache", "UNKNOWN"),
    })


@app.delete("/images/{image_id}")
def delete_image(image_id: str):
    check_id(image_id)
    if image_id not in read_metadata():
        raise HTTPException(status_code=404, detail="Image not found")
    # Delete the file first. If the photo service is down we stop here and keep the
    # metadata, so the user can simply try again later.
    photo = call_photo_service("DELETE", f"/photos/{image_id}")
    if photo.status_code not in (200, 404):
        raise HTTPException(status_code=502, detail="Photo service error")
    with file_lock:
        all_metadata = read_metadata()
        all_metadata.pop(image_id, None)
        write_metadata(all_metadata)
    cache.delete(image_id)   # invalidate the directory cache
    return {"deleted": image_id}


@app.get("/cache/stats")
def directory_cache_stats():
    return cache.stats()


@app.get("/photo-cache/stats")
def photo_cache_stats():
    response = call_photo_service("GET", "/cache/stats")
    return response.json()