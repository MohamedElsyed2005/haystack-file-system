import json
import httpx

from directory_service import main as directory_main
from photo_service import main as photo_main

IMAGE = b"\x89PNG fake image bytes"
FAKE_ID = "0" * 32


def upload(directory, data=IMAGE, name="cat.png", content_type="image/png"):
    return directory.post(f"/images?filename={name}", content=data,
                          headers={"Content-Type": content_type})


# upload / retrieve / list / delete 
def test_upload_returns_metadata(directory):
    response = upload(directory)
    assert response.status_code == 201
    meta = response.json()
    assert len(meta["id"]) == 32
    assert meta["filename"] == "cat.png"
    assert meta["size"] == len(IMAGE)


def test_each_upload_gets_a_unique_id(directory):
    first = upload(directory).json()["id"]
    second = upload(directory).json()["id"]
    assert first != second


def test_retrieve_returns_same_bytes(directory):
    image_id = upload(directory).json()["id"]
    response = directory.get(f"/images/{image_id}")
    assert response.status_code == 200
    assert response.content == IMAGE
    assert response.headers["content-type"] == "image/png"


def test_list_images(directory):
    assert directory.get("/images").json() == []
    upload(directory, name="a.png")
    upload(directory, name="b.png")
    names = [m["filename"] for m in directory.get("/images").json()]
    assert names == ["a.png", "b.png"]


def test_delete_removes_image_and_metadata(directory, photo):
    image_id = upload(directory).json()["id"]
    assert directory.delete(f"/images/{image_id}").status_code == 200
    assert directory.get(f"/images/{image_id}").status_code == 404
    assert directory.get("/images").json() == []
    assert photo.get(f"/photos/{image_id}").status_code == 404   # file is gone too


def test_metadata_is_saved_in_json_file(directory):
    image_id = upload(directory).json()["id"]
    with open(directory_main.METADATA_FILE, encoding="utf-8") as f:
        saved = json.load(f)
    assert saved[image_id]["filename"] == "cat.png"


def test_metadata_survives_restart(directory):
    image_id = upload(directory).json()["id"]
    directory_main.cache = type(directory_main.cache)(3)   # simulate a restart: empty cache
    assert directory.get(f"/images/{image_id}").content == IMAGE


# caches 
def test_directory_cache_miss_then_hit(directory):
    image_id = upload(directory).json()["id"]
    first = directory.get(f"/images/{image_id}/metadata")
    second = directory.get(f"/images/{image_id}/metadata")
    assert first.headers["X-Directory-Cache"] == "MISS"
    assert second.headers["X-Directory-Cache"] == "HIT"


def test_photo_cache_miss_then_hit(directory):
    image_id = upload(directory).json()["id"]
    first = directory.get(f"/images/{image_id}")
    second = directory.get(f"/images/{image_id}")
    assert first.headers["X-Photo-Cache"] == "MISS"
    assert second.headers["X-Photo-Cache"] == "HIT"


def test_delete_invalidates_both_caches(directory, photo):
    image_id = upload(directory).json()["id"]
    directory.get(f"/images/{image_id}")                       # fills both caches
    assert directory.get("/cache/stats").json()["size"] == 1
    assert photo.get("/cache/stats").json()["size"] == 1
    directory.delete(f"/images/{image_id}")
    assert directory.get("/cache/stats").json()["size"] == 0
    assert photo.get("/cache/stats").json()["size"] == 0


def test_photo_cache_evicts_when_full(directory, photo):
    ids = [upload(directory).json()["id"] for _ in range(4)]   # photo cache capacity is 3
    for image_id in ids:
        directory.get(f"/images/{image_id}")
    stats = photo.get("/cache/stats").json()
    assert stats["size"] == 3
    assert stats["evictions"] == 1


def test_photo_cache_stats_through_directory(directory):
    assert directory.get("/photo-cache/stats").json()["capacity"] == 3


# errors 
def test_missing_image_returns_404(directory):
    assert directory.get(f"/images/{FAKE_ID}").status_code == 404
    assert directory.get(f"/images/{FAKE_ID}/metadata").status_code == 404
    assert directory.delete(f"/images/{FAKE_ID}").status_code == 404


def test_invalid_id_returns_400(directory):
    assert directory.get("/images/not-a-valid-id").status_code == 400
    assert directory.delete("/images/not-a-valid-id").status_code == 400


def test_non_image_upload_is_rejected(directory):
    response = upload(directory, content_type="text/plain")
    assert response.status_code == 400


def test_empty_upload_is_rejected(directory):
    assert upload(directory, data=b"").status_code == 400


def test_too_large_upload_is_rejected(directory):
    big = b"x" * (directory_main.MAX_IMAGE_SIZE + 1)
    assert upload(directory, data=big).status_code == 413


def test_photo_service_rejects_bad_requests(photo):
    assert photo.get("/photos/bad-id").status_code == 400
    assert photo.get(f"/photos/{FAKE_ID}").status_code == 404
    assert photo.put(f"/photos/{FAKE_ID}", content=b"").status_code == 400


# communication failures
def break_photo_service(monkeypatch):
    """Point the directory service at a port where nothing is listening."""
    dead = httpx.Client(base_url="http://127.0.0.1:9", timeout=1)
    monkeypatch.setattr(directory_main, "photo_client", dead)


def test_upload_fails_cleanly_when_photo_service_is_down(directory, monkeypatch):
    break_photo_service(monkeypatch)
    assert upload(directory).status_code == 502
    assert directory.get("/images").json() == []   # no metadata was saved


def test_get_fails_cleanly_when_photo_service_is_down(directory, monkeypatch):
    image_id = upload(directory).json()["id"]
    break_photo_service(monkeypatch)
    assert directory.get(f"/images/{image_id}").status_code == 502


def test_delete_keeps_metadata_when_photo_service_is_down(directory, monkeypatch):
    image_id = upload(directory).json()["id"]
    break_photo_service(monkeypatch)
    assert directory.delete(f"/images/{image_id}").status_code == 502
    assert len(directory.get("/images").json()) == 1   # can be retried later
