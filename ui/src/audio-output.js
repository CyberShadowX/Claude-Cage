import { api } from "./api";
import { runtimeSocketURL } from "./client-context.mjs";
import { AudioOutput as BaseAudioOutput } from "./audio-output-controller.mjs";
import workletURL from "./audio-worklet.js?url&no-inline";

export class AudioOutput extends BaseAudioOutput {
  constructor(onState, onError, deps = {}) {
    super(onState, onError, {
      api,
      socketURL: runtimeSocketURL,
      workletURL,
      ...deps,
    });
  }
}
