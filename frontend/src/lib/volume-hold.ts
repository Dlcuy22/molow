import { VOLUME_STEP } from "./volume";

/** VolumeDirection is the sign of a held volume key: 1 up, -1 down. */
export type VolumeDirection = 1 | -1;

/** VOLUME_ACCEL_THRESHOLD_MS is how long a key stays at the base step and base
 *  interval before acceleration starts. */
export const VOLUME_ACCEL_THRESHOLD_MS = 500;

/** VOLUME_ACCEL_RAMP_MS is how long acceleration takes to reach the maximum
 *  step and the minimum interval after the threshold. */
export const VOLUME_ACCEL_RAMP_MS = 1500;

/** VOLUME_MAX_STEP is the largest step a held key reaches, 12%. */
export const VOLUME_MAX_STEP = 0.12;

/** VOLUME_BASE_INTERVAL_MS is the repeat interval before acceleration starts. */
export const VOLUME_BASE_INTERVAL_MS = 80;

/** VOLUME_MIN_INTERVAL_MS is the fastest repeat interval a held key reaches. */
export const VOLUME_MIN_INTERVAL_MS = 40;

const POLL_MS = 16;

/** VolumeHoldConfig is the live volume key configuration. The controller
 *  reads it through the provider on every press and tick, so a settings
 *  change applies from the next step without recreating the controller. */
export interface VolumeHoldConfig {
  /** Acceleration drives its own repeats with a ramping step. Off applies
   *  the configured step on every keydown, operating system auto repeat
   *  included, which is the plain step behaviour. */
  acceleration: boolean;
  /** BaseStep is the first step of a press, as a fraction of full volume. */
  baseStep: number;
  /** RampMs is how long acceleration takes to reach the maximum step and the
   *  minimum interval after the threshold, in milliseconds. */
  rampMs: number;
}

/**
 * NormalizeVolumeStep converts a panel step in percent to a volume fraction.
 * Missing or invalid values fall back to the shipped 5% step, and the result
 * clamps to the panel range of 1 to 100 percent.
 */
export function normalizeVolumeStep(pct: number | null | undefined): number {
  if (pct === null || pct === undefined || Number.isNaN(pct)) {
    return VOLUME_STEP;
  }

  return Math.min(100, Math.max(1, Math.round(pct))) / 100;
}

/**
 * NormalizeVolumeAccelRampMs converts a panel ramp in milliseconds to the
 * value the hold runs with. Missing or invalid values fall back to the
 * shipped 1500 ms ramp, and the result clamps to the panel range of 500 to
 * 5000 ms.
 */
export function normalizeVolumeAccelRampMs(ms: number | null | undefined): number {
  if (ms === null || ms === undefined || Number.isNaN(ms)) {
    return VOLUME_ACCEL_RAMP_MS;
  }

  return Math.min(5000, Math.max(500, Math.round(ms)));
}

/**
 * VolumeKeyHold is the hold state machine for one volume key. The first press
 * applies the base step at once, so a tap feels the same as before. Auto
 * repeat keydowns from the operating system are ignored while the same
 * direction is held: tick drives the repeats instead, first at the base step
 * and interval, then with the step and interval ramped toward their limits.
 */
export class VolumeKeyHold {
  private dir: VolumeDirection | 0 = 0;
  private pressStartTime = 0;
  private lastTickTime = 0;

  /** CurrentDir is the held direction, or 0 when no key is held. */
  get currentDir(): VolumeDirection | 0 {
    return this.dir;
  }

  /** IsHolding reports whether a direction is currently held. */
  get isHolding(): boolean {
    return this.dir !== 0;
  }

  /**
   * KeyDown starts a hold, or restarts it in the other direction, and returns
   * the base step to apply. A repeated keydown in the held direction returns
   * null, because tick owns the repeats from that point.
   */
  keyDown(dir: VolumeDirection, now: number, baseStep: number = VOLUME_STEP): number | null {
    if (this.dir === dir) {
      return null;
    }
    this.dir = dir;
    this.pressStartTime = now;
    this.lastTickTime = now;

    return dir * baseStep;
  }

  /**
   * Tick returns the next step to apply at now, or null when the repeat
   * interval has not elapsed. At most one step is due per tick, so a timer
   * that wakes late does not burst to catch up.
   */
  tick(
    now: number,
    baseStep: number = VOLUME_STEP,
    rampMs: number = VOLUME_ACCEL_RAMP_MS,
  ): number | null {
    if (this.dir === 0) {
      return null;
    }
    const held = now - this.pressStartTime;
    const elapsed = now - this.lastTickTime;

    if (held < VOLUME_ACCEL_THRESHOLD_MS) {
      if (elapsed < VOLUME_BASE_INTERVAL_MS) {
        return null;
      }
      this.lastTickTime = now;

      return this.dir * baseStep;
    }

    // Quadratic ease-in: the step stays near the base step early in the ramp
    // for fine control, then builds momentum as the hold continues. Squaring
    // the clamped progress keeps the same endpoint and top speed as a linear
    // ramp would reach at rampMs.
    const rawRamp = Math.min((held - VOLUME_ACCEL_THRESHOLD_MS) / Math.max(1, rampMs), 1);
    const ramp = rawRamp * rawRamp;
    // The ramp target never drops below the configured base step: a base step
    // above VOLUME_MAX_STEP keeps its step and accelerates by interval only.
    const basePct = baseStep * 100;
    const maxPct = Math.max(VOLUME_MAX_STEP * 100, basePct);
    const stepPct = Math.round(basePct + ramp * (maxPct - basePct));
    const interval = Math.max(
      VOLUME_MIN_INTERVAL_MS,
      VOLUME_BASE_INTERVAL_MS - ramp * (VOLUME_BASE_INTERVAL_MS - VOLUME_MIN_INTERVAL_MS),
    );
    if (elapsed < interval) {
      return null;
    }
    this.lastTickTime = now;

    return (this.dir * stepPct) / 100;
  }

  /** KeyUp ends the hold when the released key is the held direction. */
  keyUp(dir: VolumeDirection): void {
    if (this.dir === dir) {
      this.dir = 0;
    }
  }

  /** Reset ends any hold without applying a step. */
  reset(): void {
    this.dir = 0;
  }
}

/** VolumeHoldClock is the time and timer source a VolumeHoldController runs
 *  on. Tests inject a fake clock so the ramp runs on explicit timestamps. */
export interface VolumeHoldClock {
  now(): number;
  setInterval(callback: () => void, ms: number): unknown;
  clearInterval(id: unknown): void;
}

const DEFAULT_CLOCK: VolumeHoldClock = {
  now: () => performance.now(),
  setInterval: (callback, ms) => setInterval(callback, ms),
  clearInterval: (id) => clearInterval(id as ReturnType<typeof setInterval>),
};

/**
 * VolumeHoldController wires a VolumeKeyHold to a poll timer and an apply
 * callback. The timer only checks whether a step is due, so the 16 ms poll
 * never fires steps faster than the current interval allows. KeyUp and stop
 * clear the timer, so a missed keyup cannot leave volume stepping forever.
 */
export class VolumeHoldController {
  private readonly hold = new VolumeKeyHold();
  private readonly applyStep: (delta: number) => void;
  private readonly clock: VolumeHoldClock;
  private readonly config: () => VolumeHoldConfig;
  private timer: unknown = null;

  constructor(
    applyStep: (delta: number) => void,
    clock: VolumeHoldClock = DEFAULT_CLOCK,
    config: () => VolumeHoldConfig = () => ({
      acceleration: true,
      baseStep: VOLUME_STEP,
      rampMs: VOLUME_ACCEL_RAMP_MS,
    }),
  ) {
    this.applyStep = applyStep;
    this.clock = clock;
    this.config = config;
  }

  /**
   * KeyDown applies the first step of a press. With acceleration off every
   * keydown, auto repeat included, applies the configured step and no timer
   * runs. With acceleration on it starts a hold and the poll timer.
   */
  keyDown(dir: VolumeDirection): void {
    const cfg = this.config();
    if (!cfg.acceleration) {
      this.hold.reset();
      this.stopTimer();
      this.applyStep(dir * cfg.baseStep);

      return;
    }
    const delta = this.hold.keyDown(dir, this.clock.now(), cfg.baseStep);
    if (delta !== null) {
      this.applyStep(delta);
    }
    this.startTimer();
  }

  /** KeyUp ends the hold for dir and stops the timer when nothing is held. */
  keyUp(dir: VolumeDirection): void {
    this.hold.keyUp(dir);
    if (!this.hold.isHolding) {
      this.stopTimer();
    }
  }

  /** Stop ends any hold and clears the timer. */
  stop(): void {
    this.hold.reset();
    this.stopTimer();
  }

  private startTimer(): void {
    if (this.timer !== null) {
      return;
    }
    this.timer = this.clock.setInterval(() => this.onTick(), POLL_MS);
  }

  private stopTimer(): void {
    if (this.timer === null) {
      return;
    }
    this.clock.clearInterval(this.timer);
    this.timer = null;
  }

  private onTick(): void {
    const cfg = this.config();
    if (!cfg.acceleration) {
      this.hold.reset();
      this.stopTimer();

      return;
    }
    const delta = this.hold.tick(this.clock.now(), cfg.baseStep, cfg.rampMs);
    if (delta !== null) {
      this.applyStep(delta);
    }
    if (!this.hold.isHolding) {
      this.stopTimer();
    }
  }
}
