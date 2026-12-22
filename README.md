# Haystack File System (Lab 3, Go)

A small distributed photo store inspired by the Haystack paper.
Alexandria National University, College of Computing, Cyber Security Program, Distributed Processing.

Written in **Go** using only the standard library (no external packages to install).

```
Browser --> NGINX (:8080) --> Directory Service (:8001) --HTTP--> Photo Storage Service (:8002)
            Computer A         Computer A                          Computer B
                               metadata JSON + directory cache     image files + photo cache
```

| Part | Where | What it does |
|---|---|---|
| NGINX | Computer A, port 8080 | Serves the web page, forwards `/api/...` to the Directory Service |
| Directory Service | Computer A, port 8001 | Image metadata in `data/metadata.json`, its own in-memory cache, calls the Photo Service over HTTP |
| Photo Storage Service | Computer B, port 8002 | Image files in `data/photos/`, its own in-memory cache |

Each service creates its own cache object (`cache/cache.go`: a map + mutex, least-recently-used eviction). The two services run as separate programs (on separate computers), so the caches share nothing.

## Project layout
```
cmd/directory/main.go   starts the Directory Service (reads environment variables)
cmd/photo/main.go       starts the Photo Storage Service
directory/directory.go  Directory Service: endpoints, JSON file, calls to the Photo Service
photo/photo.go          Photo Storage Service: endpoints, files on disk
cache/cache.go          the in-memory cache used by both services
*_test.go               automated tests (in cache/, photo/, directory/)
frontend/               index.html, style.css, app.js
nginx/nginx.conf
data/                   runtime data (not in git)
reports/report.tex
```

## API (through NGINX, base `http://localhost:8080/api`)

| Method and path | Meaning |
|---|---|
| `POST /images?filename=x.png` | Upload (body = raw image, `Content-Type: image/...`). Returns metadata with the new id |
| `GET /images` | List metadata of all images |
| `GET /images/{id}` | Get the image. Headers `X-Directory-Cache` and `X-Photo-Cache` show HIT or MISS |
| `GET /images/{id}/metadata` | Get metadata only (directory cache) |
| `DELETE /images/{id}` | Delete image, metadata and cached copies |
| `GET /cache/stats` | Directory cache statistics |
| `GET /photo-cache/stats` | Photo cache statistics |

Errors: `400` bad id / not an image / empty file, `404` not found, `413` larger than 5 MB, `502` photo service unreachable, `504` photo service timed out.

## 1. Run everything on ONE computer (development only)

This is only for development. It does **not** satisfy the two-computer requirement (see section 2).

### 1.1 Install Go
Download the Windows installer (`.msi`) from https://go.dev/dl/ (Go 1.22 or newer is required), run it, then **open a new PowerShell window** and check:
```powershell
go version
```
There are no dependencies to install: the project uses only Go's standard library, so there is no `pip install` / `go get` step.

### 1.2 Build (optional)
You can run the programs directly with `go run` (step 1.4), or build two `.exe` files first:
```powershell
go build -o bin\photo.exe .\cmd\photo
go build -o bin\directory.exe .\cmd\directory
```

### 1.3 Environment variables
Every setting has a working default, so for one computer you can skip this. `.env.example` lists all variables. To set one in the current PowerShell window (before starting the program that uses it):
```powershell
$env:PHOTO_CACHE_CAPACITY = "20"
$env:DIRECTORY_CACHE_CAPACITY = "50"
```

### 1.4 Start the services (one PowerShell window each, in the project folder)
```powershell
# Window 1 - Photo Storage Service
go run .\cmd\photo          # or: .\bin\photo.exe

# Window 2 - Directory Service
go run .\cmd\directory      # or: .\bin\directory.exe
```
The first time, Windows Defender Firewall may ask whether to allow the program: click **Allow access**.

### 1.5 Start NGINX
Download the Windows zip from https://nginx.org/en/download.html and unzip it, e.g. to `C:\nginx`. From the **project folder**:
```powershell
C:\nginx\nginx.exe -p "$PWD" -c nginx/nginx.conf
```
To stop it: `taskkill /f /im nginx.exe`. If it does not start, read `nginx\error.log`.

### 1.6 Use it
Open http://localhost:8080 . Choose an image, click **Upload**. Each image card shows `Directory cache: HIT/MISS | Photo cache: HIT/MISS`. Click **Reload images** twice: the first load after an upload shows MISS for the photo cache, the next shows HIT. **Refresh** shows the cache statistics. The terminal of the Photo Service also prints a line for every read with its cache result.

Same thing from PowerShell (use `curl.exe`, not `curl`):
```powershell
# upload
curl.exe -X POST -H "Content-Type: image/png" --data-binary "@photo.png" "http://localhost:8080/api/images?filename=photo.png"
# get it (copy the id from the upload answer); headers are printed, image saved to out.png
curl.exe -s -D - -o out.png http://localhost:8080/api/images/<ID>
# list, stats, delete
curl.exe http://localhost:8080/api/images
curl.exe http://localhost:8080/api/cache/stats
curl.exe http://localhost:8080/api/photo-cache/stats
curl.exe -X DELETE http://localhost:8080/api/images/<ID>
```
Demonstrations: run the get command twice (MISS then HIT); delete and check both stats show `size` 0; stop Window 1 and try an upload (answer `502`).

### 1.7 Run the tests
```powershell
go test ./...
```
The tests start the services inside the test program (Go's `httptest`), so they need no running servers and no network. For more detail use `go test -v ./...`.

## 2. Run on TWO physical computers (final deployment)

Both computers must be on the same network (same Wi-Fi or router). Example addresses (yours will differ, find them with `ipconfig`, look for "IPv4 Address"):

- **Computer A** = `192.168.1.10` : NGINX, Directory Service, web page, `data/metadata.json`
- **Computer B** = `192.168.1.20` : Photo Storage Service, `data/photos/`

Computer A needs the whole project and Go. Computer B only needs the Photo Service: either build `bin\photo.exe` on A and copy that single file to B (no Go needed on B), or install Go on B and copy the project.

### Computer B (192.168.1.20)
1. Open the firewall port (PowerShell **as Administrator**):
   ```powershell
   New-NetFirewallRule -DisplayName "Haystack Photo Service" -Direction Inbound -Protocol TCP -LocalPort 8002 -Action Allow -Profile Any
   ```
2. Start the service. It listens on all network interfaces by default (`0.0.0.0:8002`):
   ```powershell
   .\photo.exe          # or, with Go and the project: go run .\cmd\photo
   ```
   Images are saved in a `data\photos` folder next to where you started it.

### Computer A (192.168.1.10)
1. Check that B is reachable:
   ```powershell
   ping 192.168.1.20
   Test-NetConnection 192.168.1.20 -Port 8002
   curl.exe http://192.168.1.20:8002/cache/stats
   ```
   `TcpTestSucceeded : True` and a JSON answer mean the network and firewall are fine.
2. Tell the Directory Service where B is, then start it (same window):
   ```powershell
   $env:PHOTO_SERVICE_URL = "http://192.168.1.20:8002"
   go run .\cmd\directory
   ```
3. Start NGINX from the project folder (new window):
   ```powershell
   C:\nginx\nginx.exe -p "$PWD" -c nginx/nginx.conf
   ```
4. Open http://localhost:8080 on A. To open it from another device, allow port 8080 on A (Administrator PowerShell) and browse to `http://192.168.1.10:8080`:
   ```powershell
   New-NetFirewallRule -DisplayName "Haystack NGINX" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow -Profile Any
   ```

### Proving it is really distributed
- Upload an image, then look on B: the file is in `data\photos\` there, and the metadata is in `data\metadata.json` on A only.
- Run `GET /images/<ID>` twice: `X-Photo-Cache` goes MISS then HIT, and `/api/photo-cache/stats` shows the counters from B.
- Stop the Photo Service on B and upload or get an image: the answer is `502` (or `504` after the 3 s timeout) and the page shows the error.

Troubleshooting: if `Test-NetConnection` fails, check the IP address, that the service on B is running, and the firewall rule. Disconnect VPNs.

## 3. Upload to GitHub
Create an empty repository on GitHub first, copy its URL, then in the project folder:
```powershell
git init
git checkout -b feat/haystack-http-json-nginx
git add .
git status          # check: no data\ files, no bin\ folder, no .env
git commit -m "Haystack file system in Go: directory service, photo service, caches, frontend, report"
git remote add origin <YOUR_REPOSITORY_URL>
git push -u origin feat/haystack-http-json-nginx
```
If your teacher expects the work on `main`, merge it afterwards:
```powershell
git checkout main
git merge feat/haystack-http-json-nginx
git push -u origin main
```
(If `git checkout main` says it does not exist, run `git checkout -b main` first.)

## 4. Report
`reports/report.tex` (compile with `pdflatex report.tex` twice, inside the `reports` folder, or upload it to Overleaf). Search for `TODO` to find everything you still have to fill in: team members, screenshots, measurements and deployment results.
