# Introduction

Sirene is a self-hosted application for synthesizing speech, cloning voices and transcribing audio. You can run the web app and inference on one machine or put the inference worker on a separate machine, such as a NAS with an NVIDIA GPU.

## Architecture

| Component | Role |
|---|---|
| React client | Manage voices, install models and generate speech |
| Sirene server | Go API, embedded PocketBase database, user permissions, routing, file storage and history |
| Inference worker | Go HTTP service managing native inference engines, weights and reference audio |

The web client talks only to the Sirene server. The server selects a worker with the requested model installed. It sends a voice reference when the worker does not already have it cached. The worker streams PCM or returns a WAV file. Sirene stores the result alongside the generation history.

The worker starts its own engines. For Qwen3-TTS it launches `tts-server` on a private loopback port and reuses it across requests. You only configure the worker's HTTP endpoint, normally port 8000. No extra inference port or Python environment is needed.

OpenAI and ElevenLabs requests go directly from the Sirene server to the provider.

## Models

See [Models](../reference/models) for model selection, Qwen3 precision options and upgrade instructions. Available engines depend on the worker platform. See [Docker](./docker) to deploy an inference server separately.

## Source layout

```text
apps/
  client/      React client
  server/      Go API and PocketBase
  inference/   Go worker and native engines
  internal/    Shared audio utilities
  desktop/     Wails desktop application
  cli/         Command-line client
  website/     Documentation
shared/        TypeScript types
```
