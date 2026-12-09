import assert from "node:assert/strict";
import test from "node:test";
import { AudioOutput } from "./audio-output-controller.mjs";

const flush = () => new Promise(resolve => setImmediate(resolve));

function createHarness() {
  const sockets = [];
  const posted = [];
  let context = null;

  class FakeWebSocket {
    constructor(url) {
      this.url = url;
      this.readyState = 1;
      this.binaryType = "";
      this.closed = false;
      sockets.push(this);
    }
    close() {
      if (this.closed) return;
      this.closed = true;
      this.readyState = 3;
      this.onclose?.();
    }
  }

  class FakeAudioContext {
    constructor() {
      this.state = "suspended";
      this.resumes = 0;
      this.suspends = 0;
      this.destination = {};
      this.audioWorklet = { addModule: async () => {} };
      context = this;
    }
    resume() {
      this.resumes++;
      this.state = "running";
      this.onstatechange?.();
      return Promise.resolve();
    }
    suspend() {
      this.suspends++;
      this.state = "suspended";
      this.onstatechange?.();
      return Promise.resolve();
    }
    createGain() {
      return { gain: { value: 1 }, connect() { return this; }, disconnect() {} };
    }
    close() { this.state = "closed"; return Promise.resolve(); }
  }

  class FakeAudioWorkletNode {
    constructor() {
      this.port = { postMessage(data) { posted.push(data); } };
    }
    connect() { return { connect() {} }; }
    disconnect() {}
  }

  const states = [];
  const output = new AudioOutput(
    state => states.push(state),
    () => {},
    {
      api: async () => ({ format: "s16le", sample_rate: 48000, channels: 2 }),
      socketURL: path => "ws://localhost:17777/api" + path,
      workletURL: "/assets/audio-worklet.js",
      WebSocket: FakeWebSocket,
      AudioContext: FakeAudioContext,
      AudioWorkletNode: FakeAudioWorkletNode,
    },
  );
  return {
    output, states, sockets, posted,
    get context() { return context; },
  };
}

test("silent guest suspends the host audio device and does not play PCM", async () => {
  const h = createHarness();
  try {
    h.output.setActive(true);
    await flush();
    await flush();
    assert.equal(h.sockets.length, 1, "the watcher socket stays up so playback can start later");
    assert.equal(h.sockets[0].url, "ws://localhost:17777/api/audio?demand=1");
    const ws = h.sockets[0];
    ws.onmessage({ data: JSON.stringify({ format: "s16le", sample_rate: 48000, channels: 2, demand: true }) });
    ws.onmessage({ data: JSON.stringify({ demand: false }) });
    await flush();
    assert.equal(h.context.state, "suspended");
    assert.ok(h.context.suspends >= 1);
    assert.equal(h.states.at(-1), "idle");
    const frame = new ArrayBuffer(8);
    ws.onmessage({ data: frame });
    assert.equal(h.posted.includes(frame), false, "PCM must not reach the worklet while the guest is silent");
    assert.equal(ws.closed, false);
  } finally {
    h.output.close();
  }
});

test("guest playback resumes the host audio device and forwards PCM", async () => {
  const h = createHarness();
  try {
    h.output.setActive(true);
    await flush();
    await flush();
    const ws = h.sockets[0];
    ws.onmessage({ data: JSON.stringify({ format: "s16le", sample_rate: 48000, channels: 2, demand: true }) });
    ws.onmessage({ data: JSON.stringify({ demand: false }) });
    await flush();
    const suspends = h.context.suspends;
    ws.onmessage({ data: JSON.stringify({ demand: true }) });
    await flush();
    assert.equal(h.context.state, "running");
    const frame = new ArrayBuffer(8);
    ws.onmessage({ data: frame });
    assert.equal(h.posted.at(-1), frame);
    assert.equal(h.states.at(-1), "playing");
    ws.onmessage({ data: JSON.stringify({ demand: false }) });
    await flush();
    assert.ok(h.context.suspends > suspends);
    assert.equal(h.context.state, "suspended");
    assert.equal(h.states.at(-1), "idle");
    assert.equal(ws.closed, false);
  } finally {
    h.output.close();
  }
});

test("an older server without demand still plays continuous PCM", async () => {
  const h = createHarness();
  try {
    h.output.setActive(true);
    await flush();
    await flush();
    const ws = h.sockets[0];
    ws.onmessage({ data: JSON.stringify({ format: "s16le", sample_rate: 48000, channels: 2 }) });
    await flush();
    const frame = new ArrayBuffer(8);
    ws.onmessage({ data: frame });
    assert.equal(h.posted.at(-1), frame);
    assert.equal(h.states.at(-1), "playing");
    assert.equal(h.context.state, "running");
    assert.equal(ws.closed, false);
  } finally {
    h.output.close();
  }
});

test("idle clicks do not resume the host audio device again", async () => {
  const h = createHarness();
  try {
    h.output.setActive(true);
    await flush();
    await flush();
    const resumes = h.context.resumes;
    assert.equal(h.context.state, "suspended");
    h.output.activate();
    h.output.activate();
    await flush();
    assert.equal(h.context.resumes, resumes);
    assert.equal(h.context.state, "suspended");
  } finally {
    h.output.close();
  }
});
