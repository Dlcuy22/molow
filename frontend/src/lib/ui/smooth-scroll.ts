const STIFFNESS = 170;
const DAMPING = 26;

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

  attach(el: HTMLElement, inner: HTMLElement | null) {
    this.destroy();
    this.el = el;
    this.inner = inner;
    el.addEventListener("wheel", this.onWheel, { passive: false });
    this.sync();
  }

  destroy() {
    if (this.el) {
      this.el.removeEventListener("wheel", this.onWheel);
    }
    this.cancelFrame();
    this.el = null;
    this.inner = null;
  }

  stop = () => {
    this.cancelFrame();
    this.velocity = 0;
    this.sync();
  };

  restore(pos: number) {
    this.cancelFrame();
    this.velocity = 0;
    if (!this.el) return;
    this.el.scrollTop = pos;
    this.residual = 0;
    if (this.inner) this.inner.style.transform = "";
    this.current = this.target = pos;
    this.refreshMetrics();
  }

  private cancelFrame() {
    if (this.raf !== 0) {
      cancelAnimationFrame(this.raf);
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

  private apply() {
    if (!this.el) return;
    this.el.scrollTop = this.current;
    this.residual = this.el.scrollTop - this.current;
    if (this.inner) {
      this.inner.style.transform =
        this.residual !== 0 ? "translate3d(0, " + this.residual.toFixed(3) + "px, 0)" : "";
    }
    this.refreshMetrics();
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
      this.current = this.target;
      this.velocity = 0;
      this.apply();
      this.last = 0;
      return;
    }
    this.apply();
    this.raf = requestAnimationFrame(this.step);
  };

  private onWheel = (e: WheelEvent) => {
    const el = this.el;
    if (!el) return;
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    if (getComputedStyle(el).overflowY === "visible") return;
    e.preventDefault();
    if (this.raf === 0) {
      this.sync();
      this.velocity = 0;
    }
    const unit = e.deltaMode === 1 ? 48 : e.deltaMode === 2 ? this.clientHeight || el.clientHeight : 1;
    this.target = Math.min(this.maxScroll, Math.max(0, this.target + e.deltaY * unit));
    if (this.raf === 0) {
      this.last = 0;
      this.raf = requestAnimationFrame(this.step);
    }
  };
}
