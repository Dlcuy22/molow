import { describe, expect, it } from "vitest";
import {
  normalizeVolumeAccelRampMs,
  normalizeVolumeStep,
  VolumeHoldController,
  VolumeKeyHold,
  type VolumeHoldClock,
  type VolumeHoldConfig,
} from "./volume-hold";

// VolumeKeyHold takes explicit timestamps, so every assertion states the
// millisecond it runs at. Times start at 0 unless a test says otherwise.

describe("VolumeKeyHold keyDown", () => {
  it("applies the base step on the first press", () => {
    const hold = new VolumeKeyHold();

    expect(hold.keyDown(1, 0)).toBeCloseTo(0.05, 10);
    expect(hold.keyDown(-1, 0)).toBeCloseTo(-0.05, 10);
  });

  it("ignores auto repeat keydowns in the held direction", () => {
    const hold = new VolumeKeyHold();

    expect(hold.keyDown(1, 0)).toBeCloseTo(0.05, 10);
    expect(hold.keyDown(1, 40)).toBeNull();
    expect(hold.keyDown(1, 400)).toBeNull();
  });

  it("restarts the hold when the direction flips", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);
    hold.tick(80);

    expect(hold.keyDown(-1, 100)).toBeCloseTo(-0.05, 10);
    expect(hold.tick(179)).toBeNull();
    expect(hold.tick(180)).toBeCloseTo(-0.05, 10);
  });
});

describe("VolumeKeyHold tick before acceleration", () => {
  it("steps at the base interval and not before", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    expect(hold.tick(79)).toBeNull();
    expect(hold.tick(80)).toBeCloseTo(0.05, 10);
    expect(hold.tick(159)).toBeNull();
    expect(hold.tick(160)).toBeCloseTo(0.05, 10);
  });

  it("keeps the base step up to the threshold", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    expect(hold.tick(480)).toBeCloseTo(0.05, 10);
    expect(hold.tick(500)).toBeNull();
    expect(hold.tick(560)).toBeCloseTo(0.05, 10);
  });

  it("returns null with no hold", () => {
    const hold = new VolumeKeyHold();

    expect(hold.tick(1000)).toBeNull();
  });
});

describe("VolumeKeyHold tick during acceleration", () => {
  it("eases the step and interval in quadratically halfway through the ramp", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    // At 1250 ms the raw ramp progress is halfway, squared to a quarter:
    // step 7%, interval 70 ms.
    expect(hold.tick(1250)).toBeCloseTo(0.07, 10);
    expect(hold.tick(1300)).toBeNull();
  });

  it("reaches the maximum step and minimum interval at the ramp end", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    expect(hold.tick(2000)).toBeCloseTo(0.12, 10);
    expect(hold.tick(2039)).toBeNull();
    expect(hold.tick(2040)).toBeCloseTo(0.12, 10);
  });

  it("caps the ramp after it ends", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(-1, 0);

    expect(hold.tick(5000)).toBeCloseTo(-0.12, 10);
  });
});

describe("VolumeKeyHold keyUp", () => {
  it("ends the hold only for the held direction", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    hold.keyUp(-1);
    expect(hold.isHolding).toBe(true);
    expect(hold.tick(80)).toBeCloseTo(0.05, 10);

    hold.keyUp(1);
    expect(hold.isHolding).toBe(false);
    expect(hold.currentDir).toBe(0);
    expect(hold.tick(160)).toBeNull();
  });

  it("reset ends the hold without a step", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    hold.reset();
    expect(hold.tick(80)).toBeNull();
  });
});

// The fake clock records the poll callback instead of running it, so a test
// advances time and polls by hand.
function fakeClock() {
  let now = 0;
  let callback: (() => void) | null = null;
  const clock: VolumeHoldClock = {
    now: () => now,
    setInterval: (fn) => {
      callback = fn;

      return 1;
    },
    clearInterval: () => {
      callback = null;
    },
  };

  return {
    clock,
    set: (t: number) => {
      now = t;
    },
    poll: () => callback?.(),
    running: () => callback !== null,
  };
}

describe("VolumeHoldController", () => {
  it("applies the first step at once and steps on poll ticks while held", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock);

    controller.keyDown(1);
    expect(applied).toEqual([0.05]);
    expect(fake.running()).toBe(true);

    fake.set(79);
    fake.poll();
    expect(applied).toEqual([0.05]);

    fake.set(80);
    fake.poll();
    expect(applied).toEqual([0.05, 0.05]);

    controller.keyUp(1);
    expect(fake.running()).toBe(false);
    fake.set(160);
    fake.poll();
    expect(applied).toEqual([0.05, 0.05]);
  });

  it("does not step twice for a repeated keydown in the same direction", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock);

    controller.keyDown(1);
    controller.keyDown(1);
    expect(applied).toEqual([0.05]);
  });

  it("applies the accelerated step when the poll wakes late in the hold", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock);

    controller.keyDown(1);
    fake.set(2000);
    fake.poll();
    expect(applied).toEqual([0.05, 0.12]);
  });

  it("stop ends the hold and clears the timer", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock);

    controller.keyDown(-1);
    controller.stop();
    expect(fake.running()).toBe(false);

    fake.set(80);
    fake.poll();
    expect(applied).toEqual([-0.05]);
  });

  it("acceleration off applies the configured step on every keydown and runs no timer", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const cfg: VolumeHoldConfig = { acceleration: false, baseStep: 0.1, rampMs: 1500 };
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock, () => cfg);

    controller.keyDown(1);
    controller.keyDown(1);
    controller.keyDown(1);
    expect(applied).toEqual([0.1, 0.1, 0.1]);
    expect(fake.running()).toBe(false);

    controller.keyUp(1);
    expect(applied).toEqual([0.1, 0.1, 0.1]);
  });

  it("acceleration mode uses the configured base step and ramp", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const cfg: VolumeHoldConfig = { acceleration: true, baseStep: 0.1, rampMs: 3000 };
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock, () => cfg);

    controller.keyDown(1);
    fake.set(2000);
    fake.poll();
    // Halfway through a 3000 ms ramp from a 10% base step toward the 12% max.
    expect(applied).toEqual([0.1, 0.11]);
  });

  it("turning acceleration off mid hold stops the timer at the next poll", () => {
    const applied: number[] = [];
    const fake = fakeClock();
    const cfg: VolumeHoldConfig = { acceleration: true, baseStep: 0.05, rampMs: 1500 };
    const controller = new VolumeHoldController((d) => applied.push(d), fake.clock, () => cfg);

    controller.keyDown(1);
    expect(fake.running()).toBe(true);

    cfg.acceleration = false;
    fake.set(80);
    fake.poll();
    expect(fake.running()).toBe(false);
    expect(applied).toEqual([0.05]);

    controller.keyDown(1);
    expect(applied).toEqual([0.05, 0.05]);
  });
});

describe("VolumeKeyHold configured step and ramp", () => {
  it("uses the configured base step below the maximum", () => {
    const hold = new VolumeKeyHold();

    expect(hold.keyDown(1, 0, 0.1)).toBeCloseTo(0.1, 10);
    expect(hold.tick(80, 0.1)).toBeCloseTo(0.1, 10);
    expect(hold.tick(2000, 0.1)).toBeCloseTo(0.12, 10);
  });

  it("keeps a base step above the maximum and accelerates by interval only", () => {
    const hold = new VolumeKeyHold();

    expect(hold.keyDown(1, 0, 0.2)).toBeCloseTo(0.2, 10);
    expect(hold.tick(2000, 0.2)).toBeCloseTo(0.2, 10);
  });

  it("ramps over the configured ramp time", () => {
    const hold = new VolumeKeyHold();
    hold.keyDown(1, 0);

    expect(hold.tick(2000, 0.05, 3000)).toBeCloseTo(0.07, 10);
    expect(hold.tick(3500, 0.05, 3000)).toBeCloseTo(0.12, 10);
  });
});

describe("normalizeVolumeStep", () => {
  it("falls back to 5% for missing values", () => {
    expect(normalizeVolumeStep(undefined)).toBeCloseTo(0.05, 10);
    expect(normalizeVolumeStep(null)).toBeCloseTo(0.05, 10);
    expect(normalizeVolumeStep(Number.NaN)).toBeCloseTo(0.05, 10);
  });

  it("converts percent to a fraction and clamps to 1 to 100", () => {
    expect(normalizeVolumeStep(1)).toBeCloseTo(0.01, 10);
    expect(normalizeVolumeStep(100)).toBe(1);
    expect(normalizeVolumeStep(0)).toBeCloseTo(0.01, 10);
    expect(normalizeVolumeStep(250)).toBe(1);
    expect(normalizeVolumeStep(7.6)).toBeCloseTo(0.08, 10);
  });
});

describe("normalizeVolumeAccelRampMs", () => {
  it("falls back to 1500 ms for missing values", () => {
    expect(normalizeVolumeAccelRampMs(undefined)).toBe(1500);
    expect(normalizeVolumeAccelRampMs(null)).toBe(1500);
    expect(normalizeVolumeAccelRampMs(Number.NaN)).toBe(1500);
  });

  it("clamps to 500 to 5000 ms", () => {
    expect(normalizeVolumeAccelRampMs(500)).toBe(500);
    expect(normalizeVolumeAccelRampMs(5000)).toBe(5000);
    expect(normalizeVolumeAccelRampMs(100)).toBe(500);
    expect(normalizeVolumeAccelRampMs(9999)).toBe(5000);
    expect(normalizeVolumeAccelRampMs(1750)).toBe(1750);
  });
});
