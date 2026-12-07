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
});
