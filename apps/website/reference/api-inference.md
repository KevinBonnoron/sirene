# Inference worker API

The inference service runs on port **8000** and handles all TTS model loading and processing. It is an internal API called only by the Sirene server.

## Generate Audio

```http
POST /generate
```

**Body:**

```json
{
  "backend": "kokoro",
  "text": "Hello, world!",
  "voice_path": "af_heart",
  "speed": 1.0,
  "language": "en",
  "reference_audio": null,
  "reference_text": null,
  "model_path": "kokoro-v1.0"
}
```

**Response:** `audio/wav`

Use installed model IDs, not filesystem paths. With a remote worker send `Authorization: Bearer <token>`. For cloning, pass `reference_audio_data` (an array of base64 audio data URIs) and matching `reference_text` strings. A `reference_cache_key` without audio returns HTTP 412 on a cache miss. Resend the request with its audio in that case.

ZONOS3 Mini (`backend: "zonos3"`) clones from raw reference audio without a transcript. Set `cfg_scale` from 1 to 3 to adjust speaker guidance. The default is 1.5; 1 turns guidance off without disabling cloning. Omit this field for other backends or when generating without a reference.

## Generate Audio (Streaming)

```http
POST /generate/stream
```

Same body as above.

**Response:** `audio/pcm`, mono signed 16-bit little-endian. Read `X-Sample-Rate` for the sample rate in Hz. Qwen3 streams audio during synthesis; some engines return a complete clip at once.

## Backends

### List Available Backends

```http
GET /backends
```

Returns the list of registered TTS backends.

### Get Backend Status

```http
GET /backends/:name/status
```

Returns availability, loaded model and device.

## Models

### Pull a Model

```http
POST /models/pull
```

**Body:**

```json
{
  "backend": "whisper",
  "model_id": "whisper-ggml-tiny",
  "files": [
    {
      "url": "https://huggingface.co/ggerganov/whisper.cpp/resolve/5359861c739e955e79d9a303bcbc70fb988958b1/ggml-tiny.bin",
      "path": "model.bin"
    }
  ],
  "total_size": 77691713
}
```

**Response:** Server-Sent Events stream:

```
data: {"progress": 45, "status": "downloading"}
data: {"progress": 100, "status": "complete"}
```

### Unload a Model

```http
POST /models/unload
```

**Body:**

```json
{
  "backend": "kokoro",
  "model_path": "kokoro-v1.0"
}
```

Unloads the model from the specified backend. Returns HTTP 404 if the backend does not have that model loaded, or HTTP 409 if the model is in use.

## Transcription

### Transcribe Audio

```http
POST /transcribe
```

**Body:** `multipart/form-data` with `audio` file and `model_path` (e.g. `whisper-ggml-tiny`).

**Response:**

```json
{
  "text": "transcribed text",
  "language": "en"
}
```

Uses Whisper for automatic speech recognition.
