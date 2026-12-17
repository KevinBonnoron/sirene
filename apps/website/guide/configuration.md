# Configuration

All configuration is done via environment variables. Default values work for local development.

## Server (`sirene`)

The server is a single Go binary built on PocketBase: it serves the API, the database, file storage, realtime and the web UI on one port.

| Variable | Default | Description |
|----------|---------|-------------|
| `INFERENCE_URL` | `http://localhost:8000` | Inference service seeded as the `Local` inference server on first start |
| `SIRENE_UI_DIR` | - | Serve the web UI from this directory instead of the embedded build |

Command-line flags come from PocketBase:

```bash
sirene serve --http=0.0.0.0:80 --dir=/app/db/pb_data   # start the server
sirene superuser upsert EMAIL PASSWORD --dir=...        # dashboard superuser for /_/
sirene migrate up --dir=...                             # apply pending migrations
```

The first account created in the web UI becomes the Sirene administrator. The PocketBase dashboard superuser is a separate, optional account used only for `/_/`.

## Inference worker

GPU utilization and VRAM usage are measured for the whole device, including other containers. On shared machines, leave enough free memory for the model you select.

| Variable | Default | Description |
|----------|---------|-------------|
| `INFERENCE_MODELS_PATH` | `data/models` | Models directory (`/app/data/models` in Docker) |
| `INFERENCE_DEVICE` | `auto` | `cpu` or `cuda` in the corresponding Docker image |
| `INFERENCE_MAX_LOADED_MODELS` | `2` | Number of models to keep warm; active jobs are never evicted |
| `INFERENCE_CACHE_DIR` | `data/cache/prompts` | Directory for normalized reference audio |
| `INFERENCE_CACHE_MAX_DISK_MB` | `2048` | Disk cache budget; `0` disables caching |
| `INFERENCE_HOST` | `0.0.0.0` | Bind address; use `127.0.0.1` for a local worker outside Docker |
| `INFERENCE_PORT` | `$PORT` | Override the worker port |
| `INFERENCE_AUTH_TOKEN` | - | Bearer token required on every request except `/health` |
| `SIRENE_URL` | - | Register this worker with that Sirene server at startup (with `SIRENE_REGISTRATION_TOKEN`) |
| `SIRENE_REGISTRATION_TOKEN` | - | One-hour token from Administration → Add server; only allows registering |
| `INFERENCE_PUBLIC_URL` | derived from `RAILWAY_PUBLIC_DOMAIN` or `RUNPOD_POD_ID` | URL Sirene uses to reach this worker when registering |
| `INFERENCE_NAME` | `$RAILWAY_SERVICE_NAME` or hostname | Name of the registered server |
| `PORT` | `8000` | Listening port of the Docker image (PaaS-injected) |
| `INFERENCE_ALLOW_NO_AUTH` | `false` | Allow running without a token (trusted networks only) |
| `INFERENCE_REFERENCE_RIGHTS_CONFIRMED` | `false` | Confirm permission to use the reference voices for CosyVoice3 and Chatterbox cloning |
| `ONNXRUNTIME_LIBRARY_PATH` | system loader | Path to the ONNX Runtime shared library |

## Client (Vite)

The client has no build-time configuration: it talks to the API, PocketBase and files on its own origin. In development, Vite proxies `/api` and `/_` to the Go server on port 8090.

## Desktop app

The desktop app embeds the server and bootstraps the inference worker under `~/.sirene`.

| Variable | Default | Description |
|----------|---------|-------------|
| `SIRENE_HOME` | `~/.sirene` | Data directory (database, models, cache, logs) |
| `SIRENE_INFERENCE_BINARY` | bundled worker | Override the local worker executable |
| `SIRENE_INFERENCE_DEVICE` | `cpu` | Device passed to the bundled inference worker |
| `SIRENE_UI_DIR` | - | Serve the web UI from this directory (development) |
