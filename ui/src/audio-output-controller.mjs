// Host playback follows guest demand. While nothing in the guest is playing,
// the AudioContext stays suspended so the Mac audio device is not kept awake,
// and the socket only carries the blocked Pulse subscription.
export class AudioOutput {
  constructor(onState, onError = () => {}, deps = {}) {
    this.onState = onState;
    this.onError = onError;
    this.deps = {
      api: deps.api,
      socketURL: deps.socketURL,
      workletURL: deps.workletURL,
      WebSocket: deps.WebSocket ?? globalThis.WebSocket,
      AudioContext: deps.AudioContext ?? globalThis.AudioContext,
      AudioWorkletNode: deps.AudioWorkletNode ?? globalThis.AudioWorkletNode,
      setTimeout: deps.setTimeout ?? ((callback, delay) => setTimeout(callback, delay)),
      clearTimeout: deps.clearTimeout ?? (timer => clearTimeout(timer)),
    };
    this.active = false;
    this.demand = false;
    this.demandControl = false;
    this.unlocked = false;
    this.volume = 1;
    this.generation = 0;
    this.context = null;
    this.node = null;
    this.gain = null;
    this.socket = null;
    this.opening = false;
    this.disposed = false;
    this.retry = null;
    this.preparing = null;
    this.finishing = false;
  }
  setActive(active) {
    if (this.active === active) return;
    this.active = active;
    if (active) this.activate();
    else {
      this.demand = false;
      this.disconnect();
      this.suspendPlayback();
      this.onError("");
    }
  }
  setVolume(value) {
    this.volume = value;
    if (this.gain) this.gain.gain.value = value;
  }
  activate() {
    if (this.disposed || !this.active) return;
    // The first successful resume unlocks the device. Later clicks must not
    // resume it again while the guest is silent, or CoreAudio starts and stops
    // on every key.
    if (this.unlocked) {
      this.connect();
      if (this.demand) this.resumeForDemand();
      return;
    }
    try {
      this.ensureContext();
      // Call resume directly from the pointer/key handler, before awaiting any
      // API request, so all three platform WebViews retain the user gesture.
      const resume = this.context.resume();
      if (this.context.state === "running") this.finishUnlock();
      else if (this.demand) this.onState("blocked");
      else this.onState("idle");
      void resume.then(() => {
        if (this.disposed || !this.active || this.unlocked) return;
        if (this.context.state === "running") this.finishUnlock();
        else if (this.demand) this.onState("blocked");
      }).catch(() => { if (this.demand) this.onState("blocked"); else this.onState("idle"); });
    } catch { this.onState("unsupported"); }
  }
  // A successful resume unlocks later playback. Silence must not leave the
  // device running, but the watcher still has to be connected so the next
  // real sink-input can start capture. No resume means no guest process.
  finishUnlock() {
    if (this.finishing) return;
    this.finishing = true;
    try {
      this.unlocked = true;
      this.connect();
      if (!this.demand) this.suspendPlayback();
      else if (this.context.state !== "running") this.onState("blocked");
    } finally {
      this.finishing = false;
    }
  }
  resumeForDemand() {
    try {
      this.ensureContext();
      void this.context.resume().then(() => {
        if (!this.demand || this.disposed || !this.active) return;
        if (this.context.state === "running") this.onState("playing");
        else this.onState("blocked");
      }).catch(() => this.onState("blocked"));
    } catch { this.onState("unsupported"); }
  }
  ensureContext() {
    if (this.context) return;
    const Context = this.deps.AudioContext;
    this.context = new Context({ latencyHint: "interactive" });
    this.context.onstatechange = () => {
      if (this.disposed || !this.active) return;
      if (this.context.state === "running") this.finishUnlock();
      else if (this.demand) this.onState("blocked");
      else this.onState("idle");
    };
  }
  applyDemand(demand) {
    this.demand = Boolean(demand);
    if (this.disposed || !this.active) return;
    if (this.demand) {
      this.resumeForDemand();
      return;
    }
    this.suspendPlayback();
  }
  suspendPlayback() {
    this.node?.port.postMessage("reset");
    const pending = this.context?.suspend();
    this.onState("idle");
    return pending?.catch(() => {});
  }
  disconnect() {
    this.generation++;
    this.deps.clearTimeout(this.retry);
    this.retry = null;
    this.opening = false;
    const socket = this.socket;
    this.socket = null;
    if (socket) { socket.onclose = null; socket.close(); }
    this.node?.port.postMessage("reset");
  }
  async prepare() {
    if (!this.preparing) {
      this.preparing = this.context.audioWorklet.addModule(this.deps.workletURL).then(() => {
        if (this.disposed) return;
        const Node = this.deps.AudioWorkletNode;
        this.node = new Node(this.context, "cage-audio", { numberOfInputs: 0, numberOfOutputs: 1, outputChannelCount: [2] });
        this.gain = this.context.createGain();
        this.gain.gain.value = this.volume;
        this.node.connect(this.gain).connect(this.context.destination);
      }).catch(error => { this.preparing = null; throw error; });
    }
    return this.preparing;
  }
  async connect() {
    if (!this.active || this.disposed || !this.context || this.socket || this.opening) return;
    this.deps.clearTimeout(this.retry);
    this.opening = true;
    const generation = this.generation;
    const live = () => this.active && !this.disposed && generation === this.generation;
    this.onState(this.demand ? "connecting" : "idle");
    const reconnect = () => {
      if (!live()) return;
      this.opening = false;
      this.socket = null;
      this.node?.port.postMessage("reset");
      this.onState("disconnected");
      this.retry = this.deps.setTimeout(() => this.connect(), 2500);
    };
    try {
      await this.prepare();
      const format = await this.deps.api("/audio");
      if (!live()) return;
      if (format.format !== "s16le" || format.sample_rate !== 48000 || format.channels !== 2) throw new Error("声音格式不兼容");
      this.onError("");
      const socket = new this.deps.WebSocket(this.deps.socketURL("/audio?demand=1"));
      socket.binaryType = "arraybuffer";
      this.socket = socket;
      let confirmed = false;
      socket.onmessage = ({ data }) => {
        if (!live()) return;
        if (typeof data === "string") {
          let header;
          try { header = JSON.parse(data); }
          catch { socket.close(); return; }
          if (header.format) {
            confirmed = header.format === "s16le" && header.sample_rate === 48000 && header.channels === 2;
            if (!confirmed) { socket.close(); return; }
            // demand:true is the negotiated hello. An older server omits it and
            // keeps sending PCM, which this client plays without waiting.
            this.demandControl = header.demand === true;
            if (!this.demandControl) this.applyDemand(true);
            return;
          }
          if (typeof header.demand === "boolean") {
            this.demandControl = true;
            this.applyDemand(header.demand);
          }
          return;
        }
        if (confirmed && this.demand) {
          this.onState("playing");
          this.node.port.postMessage(data, [data]);
        }
      };
      socket.onclose = reconnect;
      socket.onerror = () => socket.close();
      this.opening = false;
    } catch (error) {
      if (live()) this.onError(error.message || "声音连接未能建立，请重试");
      reconnect();
    }
  }
  close() {
    this.disposed = true;
    this.disconnect();
    this.node?.disconnect();
    this.gain?.disconnect();
    this.context?.close().catch(() => {});
  }
}
