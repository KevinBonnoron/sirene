# Models

In **Administration → Models**, choose a use case and install a model on one or more compatible workers. Each worker downloads its weights from Hugging Face. Model files stay on that worker; voices, recordings and history stay on the Sirene server. The worker image contains its native engines. It does not install packages when you select a model.

## Qwen3-TTS

- **Base** (0.6B or 1.7B): clone a voice from a recording. Provide the exact transcript and set the language of the text to synthesize.
- **CustomVoice** (0.6B or 1.7B): choose a preset speaker. The 1.7B version also accepts style instructions.
- **VoiceDesign** (1.7B): describe a voice and generate a sample. To use the result for cloning, install a cloning model too.

Choose **Q8** by default. It uses less space and memory. **BF16** keeps the original talker precision and may sound different. It does not guarantee identical speech to another inference engine, even with the same seed. Both options use the same F32 audio codec. Size estimates include the codec for each installation.

You can install both precisions. Edit the voice and choose its model variant to switch. Sirene saves that choice with the voice. Installing another variant does not change existing voices.

## ZONOS3 Mini

ZONOS3 Mini clones a voice from up to 60 seconds of raw reference audio. It infers the language from the text and does not require a transcript. The download is about 6.7 GB. If you installed the earlier three-file version, update both the server and worker, then download ZONOS3 Mini again under **Administration → Models**. Only the two missing encoders (about 5.6 GB) are downloaded. Keep your existing model directory and voices.

To adjust how strongly the recording guides the voice, open the tuning panel on a generated take in Studio. In the advanced section of the global controls, adjust **CFG** and regenerate the take. Start at **1.5**. Setting it to **1** turns off extra guidance, not cloning. Higher values (up to **3**) can change pronunciation as well as voice similarity.

## Other models

Piper and Kokoro use ONNX Runtime and eSpeak NG. Import a custom Piper voice with its `.onnx` file and matching `.onnx.json` configuration. Whisper uses multilingual GGML weights. OmniVoice needs a transcript for cloning. Check the license on each model before using generated audio commercially.

Voxtral supports preset voices only. Chatterbox (GPU) and CosyVoice3 support English cloning. For these two engines, only set `INFERENCE_REFERENCE_RIGHTS_CONFIRMED=true` on a worker when you have permission to use the reference recordings. The engine includes a spoken AI disclosure in the generated sound. CosyVoice3 requires an exact transcript.

For cloning with a transcript, keep the first recording within **30 seconds** for Qwen3 Base and OmniVoice or **20 seconds** for CosyVoice3. If it is longer, trim both the recording and the transcript. Additional recordings are used only when they fit in full within the remaining time.

Cloud voices use OpenAI or ElevenLabs directly from the Sirene server. No local weights are required.

## Upgrading from the Python worker

Back up the database and model volume first. Upgrade the server and workers together. Existing compatible Piper and Kokoro files can stay in place. Reinstall Qwen3-TTS, Whisper and other models that changed format, then edit affected voices to choose an installed model. Retired models no longer appear in the catalog. The upgrade does not delete old model directories, recordings or history. Keep your old volumes until you have tested the replacement.

On desktop, once the upgraded app generates speech, quit it. To reclaim space under `~/.sirene` (or `SIRENE_HOME`), you can remove the old `python`, `python.staging`, `inference` and `packages` directories and the Python caches `cache/prompts/audio` and `cache/prompts/prompts`. Sirene does not remove them automatically. Keep `pb_data`, `models`, `cache/prompts/references` and `logs`.

## Storage

`INFERENCE_MODELS_PATH` contains one directory per model ID, e.g. `qwen3-tts-1.7B-gguf-q8/talker.gguf` and `qwen3-tts-1.7B-gguf-q8/codec.gguf`. A model becomes available only after its download completes. The reference cache can be cleared independently of model files.
