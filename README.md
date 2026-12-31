# MyTube (Go)

Fast, single-user local YouTube feed for Linux and Windows showing only the channels, playlists, and videos you choose.

## Data Directory

Set `MYTUBE_DATA_DIR` (defaults to `/mnt/d/ToolData/mytube` on Linux and `D:\ToolData\mytube` on Windows).
At normal startup, MyTube **refuses to start** if the data directory or `mytube.db` is missing or read-only (for example if `D:` is not mounted).

To create a fresh database explicitly:

```bash
mytube init
```

To import from the old Python app's database (opens source read-only, safe to re-run):

```bash
mytube import --from /mnt/d/PythonTools/mytube/mytube.db
```

## Development

```bash
task gen    # regenerate sqlc code
task check  # gofumpt check, go vet, staticcheck, tests
task dev    # run Go API (air) + Vite dev server with API proxy
```

Open `http://127.0.0.1:5173` during development. Production frontend builds and cross-platform release binaries are built on GitHub Actions.

## Install / Update

Linux:
```bash
./install.sh
```

Windows (PowerShell):
```powershell
.\install.ps1
```
