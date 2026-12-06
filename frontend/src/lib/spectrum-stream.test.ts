import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const eventHandlers = new Map<string, (ev: { data: unknown }) => void>();
const spectrumStreamURLCall = vi.fn<() => Promise<string>>();

vi.mock("@wailsio/runtime", () => ({
  Events: {
    On: (name: string, handler: (ev: { data: unknown }) => void) => {
      eventHandlers.set(name, handler);
      return () => {
        if (eventHandlers.get(name) === handler) {
          eventHandlers.delete(name);
        }
      };
    },
  },
}));

vi.mock("../../bindings/github.com/dlcuy22/molow/backend", () => ({
  PlayerService: {
    SpectrumStreamURL: () => spectrumStreamURLCall(),
  },
}));

class FakeWebSocket {
  static instances: FakeWebSocket[] = [];
  readonly url: string;
  binaryType = "blob";
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;

  constructor(url: string) {
    this.url = url;
    FakeWebSocket.instances.push(this);
  }

  close() {
    this.closed = true;
  }
}

describe("onSpectrum binary WebSocket delivery", () => {
  const originalWebSocket = globalThis.WebSocket;

  beforeEach(() => {
    FakeWebSocket.instances = [];
    eventHandlers.clear();
    spectrumStreamURLCall.mockReset();
    (globalThis as { WebSocket?: unknown }).WebSocket = FakeWebSocket;
  });

  afterEach(() => {
    (globalThis as { WebSocket?: unknown }).WebSocket = originalWebSocket;
  });

  it("decodes packed float32 ArrayBuffers and closes socket on unsubscribe", async () => {
    spectrumStreamURLCall.mockResolvedValue("ws://127.0.0.1:43210/token/spectrum");
    const { onSpectrum } = await import("./store");

    const received: Float32Array[] = [];
    const unsub = onSpectrum((bands) => {
      received.push(bands as Float32Array);
    });

    await vi.waitFor(() => {
      expect(FakeWebSocket.instances.length).toBe(1);
    });

    const ws = FakeWebSocket.instances[0];
    expect(ws.binaryType).toBe("arraybuffer");
    ws.onopen?.();

    const frame = new Float32Array([0.125, 0.5, 0.875]);
    ws.onmessage?.({ data: frame.buffer });

    expect(received).toHaveLength(1);
    expect(Array.from(received[0])).toEqual([0.125, 0.5, 0.875]);

    // Stray molo:spectrum events are ignored while binary WS is open.
    eventHandlers.get("molo:spectrum")?.({ data: [0.9, 0.9, 0.9] });
    expect(received).toHaveLength(1);

    unsub();
    expect(ws.closed).toBe(true);
    expect(eventHandlers.has("molo:spectrum")).toBe(false);
  });

  it("falls back to molo:spectrum event frames when WS URL is unavailable", async () => {
    spectrumStreamURLCall.mockResolvedValue("");
    const { onSpectrum } = await import("./store");

    const received: number[][] = [];
    const unsub = onSpectrum((bands) => {
      received.push(Array.from(bands));
    });

    await vi.waitFor(() => {
      expect(spectrumStreamURLCall).toHaveBeenCalled();
    });
    expect(FakeWebSocket.instances.length).toBe(0);

    eventHandlers.get("molo:spectrum")?.({ data: [0.25, 0.75] });
    expect(received).toEqual([[0.25, 0.75]]);

    unsub();
  });
});
