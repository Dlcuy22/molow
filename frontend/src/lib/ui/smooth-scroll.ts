const STIFFNESS = 170;
const DAMPING = 26;

export interface SmoothScrollEnv {
  requestFrame?: (cb: FrameRequestCallback) => number;
  cancelFrame?: (id: number) => void;
  getOverflowY?: (el: HTMLElement) => string;
  reducedMotionQuery?: () => MediaQueryList | null;
}

/**
 * Wheel smoothing for a vertical scroller. A critically damped spring chases
 * the accumulated wheel target so bursts accelerate and settle instead of
 * jumping, and the fractional pixel remainder rides on the inner element's
 * transform because scrollTop snaps to whole pixels.
 */
export class SmoothScroll {
  private el: HTMLElement | null = null;
  private inner: HTMLElement | null = null;
  private target = 0;
  private current = 0;
  private velocity = 0;
  private residual = 0;
  private raf = 0;
  private last = 0;
  private maxScroll = 0;
  private clientHeight = 0;
  private lastTransform = "";
  private willChangeActive = false;
  private reducedMotion = false;
  private ro: ResizeObserver | null = null;
  private mql: MediaQueryList | null = null;
  private readonly reqFrame: (cb: FrameRequestCallback) => number;
  private readonly cancelReqFrame: (id: number) => void;
  private readonly getOverflowY: (el: HTMLElement) => string;
  private readonly queryReducedMotion: () => MediaQueryList | null;

  constructor(env: SmoothScrollEnv = {}) {
    this.reqFrame = env.requestFrame ?? ((cb) => requestAnimationFrame(cb));
    this.cancelReqFrame = env.cancelFrame ?? ((id) => cancelAnimationFrame(id));
    this.getOverflowY =
      env.getOverflowY ??
      ((el) => (typeof getComputedStyle === "function" ? getComputedStyle(el).overflowY : "auto"));
    this.queryReducedMotion =
      env.reducedMotionQuery ??
      (() =>
        typeof window !== "undefined" && typeof window.matchMedia === "function"
          ? window.matchMedia("(prefers-reduced-motion: reduce)")
          : null);
  }

  attach(el: HTMLElement, inner: HTMLElement | null) {
    this.destroy();
    this.el = el;
    this.inner = inner;
    el.addEventListener("wheel", this.onWheel, { passive: false });
    if (typeof ResizeObserver !== "undefined") {
      this.ro = new ResizeObserver(() => this.refreshMetrics());
      this.ro.observe(el);
      if (inner) {
        this.ro.observe(inner);
      }
    }
    this.mql = this.queryReducedMotion();
    if (this.mql) {
      this.reducedMotion = this.mql.matches;
      this.mql.addEventListener?.("change", this.onReducedMotionChange);
    }
    this.sync();
  }

  destroy() {
    if (this.el) {
      this.el.removeEventListener("wheel", this.onWheel);
    }
    this.ro?.disconnect();
    this.ro = null;
    this.mql?.removeEventListener?.("change", this.onReducedMotionChange);
    this.mql = null;
    this.cancelFrame();
    this.setWillChange(false);
    this.el = null;
    this.inner = null;
    this.lastTransform = "";
    this.reducedMotion = false;
  }

  stop = () => {
    this.cancelFrame();
    this.velocity = 0;
    this.setWillChange(false);
    this.sync();
  };

  restore(pos: number) {
    this.cancelFrame();
    this.velocity = 0;
    this.setWillChange(false);
    if (!this.el) return;
    this.el.scrollTop = pos;
    this.residual = 0;
    if (this.inner && this.lastTransform !== "") {
      this.inner.style.transform = "";
      this.lastTransform = "";
    }
    this.current = this.target = pos;
    this.refreshMetrics();
  }

  private setWillChange(active: boolean) {
    if (this.willChangeActive === active) return;
    this.willChangeActive = active;
    if (this.inner) {
      this.inner.style.willChange = active ? "transform" : "";
    }
  }

  private onReducedMotionChange = (e: MediaQueryListEvent) => {
    this.reducedMotion = e.matches;
  };

  private cancelFrame() {
    if (this.raf !== 0) {
      this.cancelReqFrame(this.raf);
    }
    this.raf = 0;
    this.last = 0;
  }

  private refreshMetrics() {
    if (!this.el) return;
    this.clientHeight = this.el.clientHeight;
    this.maxScroll = Math.max(0, this.el.scrollHeight - this.clientHeight);
  }

  private sync() {
    if (!this.el) return;
    this.current = this.el.scrollTop - this.residual;
    this.target = this.current;
    this.refreshMetrics();
  }

  private apply(active: boolean) {
    if (!this.el) return;
    this.el.scrollTop = this.current;
    this.residual = this.el.scrollTop - this.current;
    if (this.inner) {
      // Keep the composited layer alive across integer-pixel crossings while
      // gliding, then drop both transform and will-change once settled.
      const next =
        this.residual !== 0
          ? "translate3d(0, " + this.residual.toFixed(3) + "px, 0)"
          : active
            ? "translate3d(0, 0px, 0)"
            : "";
      if (next !== this.lastTransform) {
        this.inner.style.transform = next;
        this.lastTransform = next;
      }
    }
  }

  private step = (now: number) => {
    this.raf = 0;
    if (!this.el) return;
    const dt = this.last === 0 ? 1 / 60 : Math.min(0.05, Math.max(0.001, (now - this.last) / 1000));
    this.last = now;
    const steps = Math.max(1, Math.ceil(dt / 0.008));
    const h = dt / steps;
    for (let i = 0; i < steps; i++) {
      this.velocity += (-STIFFNESS * (this.current - this.target) - DAMPING * this.velocity) * h;
      this.current += this.velocity * h;
    }
    if (Math.abs(this.target - this.current) < 0.05 && Math.abs(this.velocity) < 2) {
      this.current = Math.round(this.target);
      this.velocity = 0;
      this.apply(false);
      this.setWillChange(false);
      this.last = 0;
      return;
    }
    this.apply(true);
    this.raf = this.reqFrame(this.step);
  };

  private onWheel = (e: WheelEvent) => {
    const el = this.el;
    if (!el || this.reducedMotion) return;
    if (this.raf === 0) {
      if (this.getOverflowY(el) === "visible") return;
      this.sync();
      this.velocity = 0;
    }
    e.preventDefault();
    const unit = e.deltaMode === 1 ? 48 : e.deltaMode === 2 ? this.clientHeight || el.clientHeight : 1;
    this.target = Math.min(this.maxScroll, Math.max(0, this.target + e.deltaY * unit));
    if (this.raf === 0) {
      this.setWillChange(true);
      this.last = 0;
      this.raf = this.reqFrame(this.step);
    }
  };
}
