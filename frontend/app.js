// All requests go through NGINX: /api/... is forwarded to the Directory Service.
const API = "/api";

function showMessage(text, isError) {
  const p = document.getElementById("message");
  p.textContent = text;
  p.className = isError ? "error" : "ok";
}

async function errorText(response) {
  try {
    const body = await response.json();
    return body.detail;
  } catch (e) {
    return "HTTP " + response.status;
  }
}

async function uploadImage() {
  const file = document.getElementById("fileInput").files[0];
  if (!file) {
    showMessage("Please choose an image first.", true);
    return;
  }
  const url = API + "/images?filename=" + encodeURIComponent(file.name);
  const response = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": file.type },
    body: file,
  });
  if (response.ok) {
    const meta = await response.json();
    showMessage("Uploaded. Image id: " + meta.id, false);
    loadImages();
  } else {
    showMessage("Upload failed: " + (await errorText(response)), true);
  }
}

async function deleteImage(id) {
  const response = await fetch(API + "/images/" + id, { method: "DELETE" });
  if (response.ok) {
    showMessage("Deleted " + id, false);
    loadImages();
  } else {
    showMessage("Delete failed: " + (await errorText(response)), true);
  }
}

// Fetch one image and show it together with the cache result (HIT or MISS).
async function addCard(meta) {
  const card = document.createElement("div");
  card.className = "card";

  const img = document.createElement("img");
  const info = document.createElement("div");
  const name = document.createElement("strong");
  name.textContent = meta.filename;
  const cacheInfo = document.createElement("div");
  const button = document.createElement("button");
  button.textContent = "Delete";
  button.onclick = () => deleteImage(meta.id);

  const response = await fetch(API + "/images/" + meta.id);
  if (response.ok) {
    img.src = URL.createObjectURL(await response.blob());
    cacheInfo.textContent =
      "Directory cache: " + response.headers.get("X-Directory-Cache") +
      " | Photo cache: " + response.headers.get("X-Photo-Cache");
  } else {
    cacheInfo.textContent = "Error: " + (await errorText(response));
    cacheInfo.className = "error";
  }

  info.append(name, cacheInfo, button);
  card.append(img, info);
  document.getElementById("gallery").append(card);
}

async function loadImages() {
  const gallery = document.getElementById("gallery");
  gallery.innerHTML = "";
  const response = await fetch(API + "/images");
  if (!response.ok) {
    showMessage("Could not load the image list: " + (await errorText(response)), true);
    return;
  }
  const images = await response.json();
  for (const meta of images) {
    await addCard(meta);
  }
  loadStats();
}

async function loadStats() {
  const directory = await fetch(API + "/cache/stats");
  document.getElementById("directoryStats").textContent =
    JSON.stringify(await directory.json(), null, 2);

  const photo = await fetch(API + "/photo-cache/stats");
  document.getElementById("photoStats").textContent = photo.ok
    ? JSON.stringify(await photo.json(), null, 2)
    : "Photo service unavailable";
}

document.getElementById("uploadButton").onclick = uploadImage;
document.getElementById("reloadButton").onclick = loadImages;
document.getElementById("statsButton").onclick = loadStats;
loadImages();
