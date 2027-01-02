import { describe, expect, it } from "vitest";
import { render } from "svelte/server";
import SeekBar from "./SeekBar.svelte";

describe("SeekBar", () => {
  it("renders bar variant with single seek range input", () => {
    const { body } = render(SeekBar, {
      props: { position: 30000, duration: 120000, variant: "bar" },
    });

    expect(body.match(/type="range"/g)).toHaveLength(1);
    expect(body).toContain('aria-label="Seek"');
    expect(body).toContain('aria-valuetext="0:30 of 2:00"');
  });

  it("renders edge variant with single seek range input", () => {
    const { body } = render(SeekBar, {
      props: { position: 0, duration: 0, variant: "edge", side: "top" },
    });

    expect(body.match(/type="range"/g)).toHaveLength(1);
    expect(body).toContain("disabled");
  });

  it("holds seekTarget in range value while seekLoading is active", () => {
    const { body } = render(SeekBar, {
      props: {
        position: 10000,
        duration: 240000,
        seekLoading: true,
        seekTarget: 180000,
      },
    });

    expect(body).toContain('aria-valuetext="3:00 of 4:00"');
  });

  it("renders buffered bar behind fill and clamps values", () => {
    const { body: bar } = render(SeekBar, {
      props: { position: 30000, duration: 120000, buffered: 0.65, variant: "bar", tone: "fg" },
    });
    expect(bar).toContain("seek-buffered");
    expect(bar).toContain("scaleX(0.65)");
    expect(bar.indexOf("seek-buffered")).toBeLessThan(bar.indexOf("seek-fill"));

    const { body: clamped } = render(SeekBar, {
      props: { position: 30000, duration: 120000, buffered: 1.5, variant: "edge" },
    });
    expect(clamped).toContain("seek-buffered");
    expect(clamped).toContain("scaleX(1)");

    const { body: none } = render(SeekBar, {
      props: { position: 30000, duration: 120000, buffered: 0, variant: "bar" },
    });
    expect(none).not.toContain("seek-buffered");
  });
});
