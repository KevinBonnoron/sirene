# API Server

The Sirene server (Go, built on PocketBase) serves the API under `/api` on the same port as the web UI (8090 in development, 80 in Docker). It validates requests, resolves voices and parameters, and forwards local inference requests to a worker.

## Generation

### Generate Speech

```http
POST /api/generate
```

**Body:**

```json
{
  "input": "Hello, world!",
  "voice": "voice_id",
  "speed": 1.0
}
```

**Response:** Buffered audio. Local voices return `audio/wav`; cloud voices use the provider's `Content-Type`.

For a ZONOS3 Mini voice, add `"tuning": { "cfgScale": 1.5 }` to adjust speaker guidance for this take. Valid values are 1 to 3. Omit the field for the default (1.5) or set it to 1 to disable guidance.

### Stream Speech

```http
POST /api/generate/stream
```

Send the same body as for `POST /api/generate`. Check `Content-Type` before decoding the response:

- **Local voices:** `application/octet-stream` contains raw signed 16-bit little-endian PCM without a WAV header. Read the sample rate in Hz from `X-Sample-Rate`. `X-Channels` is `1` (mono) and `X-Bits-Per-Sample` is `16`.
- **Cloud voices:** The server buffers the audio and returns it with the provider's `Content-Type`.

## Voices

### List Voices

```http
GET /api/voices
```

### Create a Voice

```http
POST /api/voices
```

**Body:** `multipart/form-data` with name, description, language, avatar.

### Get Voice Details

```http
GET /api/voices/:id
```

### Update a Voice

```http
PUT /api/voices/:id
```

### Delete a Voice

```http
DELETE /api/voices/:id
```

### Add a Sample

```http
POST /api/voices/:id/samples
```

**Body:** `multipart/form-data` with audio file and transcript.

### Delete a Sample

```http
DELETE /api/voices/:id/samples/:sid
```

## Models

### Get Model Catalog

```http
GET /api/models/catalog
```

Returns the list of available models from embedded manifests.

### Get Installed Models

```http
GET /api/models/installed
```

Scans the filesystem to list installed models.

### Pull a Model

```http
GET /api/models/:id/pull
```

**Response:** Server-Sent Events stream with download progress:

```
data: {"progress": 45, "speed": "12.5 MB/s", "status": "downloading"}
data: {"progress": 100, "status": "complete"}
```

### Delete a Model

```http
DELETE /api/models/:id
```

### Model Events

```http
GET /api/models/events
```

SSE stream notifying filesystem changes (model installed/removed).

## Transcription

### Transcribe Audio

```http
POST /api/transcribe
```

**Body:** `multipart/form-data` with `audio` file.

**Response:**

```json
{
  "text": "transcribed text",
  "language": "en"
}
```

## History

### List Generations

```http
GET /api/generations
```

Paginated list with filters: voice, model, language, date.

### Get Generation Details

```http
GET /api/generations/:id
```

### Delete a Generation

```http
DELETE /api/generations/:id
```

## System

### Health Check

```http
GET /api/health
```

### Version

```http
GET /api/version
```
