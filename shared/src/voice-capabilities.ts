export interface VoiceCapabilities {
  speed: boolean;
  pitch: boolean;
  variation: boolean;
  perWordSpeed: boolean;
  defaultCfgScale?: number;
}

const LOCAL: VoiceCapabilities = { speed: true, pitch: true, variation: true, perWordSpeed: false };
const CLOUD: VoiceCapabilities = { speed: true, pitch: false, variation: false, perWordSpeed: false };

const CAPABILITIES: Record<string, VoiceCapabilities> = {
  kokoro: { ...LOCAL, variation: false },
  zonos3: { ...LOCAL, defaultCfgScale: 1.5 },
  elevenlabs: CLOUD,
  openai: CLOUD,
};

export function getVoiceCapabilities(backend: string | undefined | null): VoiceCapabilities {
  if (!backend) {
    return { speed: false, pitch: false, variation: false, perWordSpeed: false };
  }
  return CAPABILITIES[backend] ?? LOCAL;
}

// Deliberately not keyed on `pitch`: a global pitch offset is post-processing, while the
// per-word panel edits a pitch curve and per-word rates that no backend consumes yet.
export function hasPerWordTuning(capabilities: VoiceCapabilities): boolean {
  return capabilities.perWordSpeed;
}
