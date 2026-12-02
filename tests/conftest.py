"""
Test setup: each test gets fresh temporary folders and fresh caches.
The Directory Service normally talks to the Photo Service over the network. In the tests
we give it a TestClient of the Photo Service instead, so no network is needed.
"""
import pytest
from fastapi.testclient import TestClient

from directory_service import main as directory_main
from directory_service.cache import Cache as DirectoryCache
from photo_service import main as photo_main
from photo_service.cache import Cache as PhotoCache


@pytest.fixture
def photo(tmp_path, monkeypatch):
    monkeypatch.setattr(photo_main, "PHOTO_DIR", str(tmp_path / "photos"))
    monkeypatch.setattr(photo_main, "cache", PhotoCache(3))
    return TestClient(photo_main.app)


@pytest.fixture
def directory(tmp_path, monkeypatch, photo):
    monkeypatch.setattr(directory_main, "METADATA_FILE", str(tmp_path / "metadata.json"))
    monkeypatch.setattr(directory_main, "cache", DirectoryCache(3))
    monkeypatch.setattr(directory_main, "photo_client", photo)
    return TestClient(directory_main.app)
