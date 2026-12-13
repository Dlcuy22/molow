import { describe, expect, it, vi } from "vitest";
import { render } from "svelte/server";
import Modal from "./Modal.svelte";

// SSR render pins the button set per role; click wiring is onMount behavior.

describe("Modal", () => {
  it("message role shows the title, body, and a single OK button", () => {
    const { body } = render(Modal, {
      props: { title: "Heads up", body: "Something happened.", onclose: () => {} },
    });

    expect(body).toContain("Heads up");
    expect(body).toContain("Something happened.");
    expect(body).toContain(">OK<");
    expect(body).not.toContain("Try Again");
  });

  it("warning role adds the default recovery action beside OK", () => {
    const { body } = render(Modal, {
      props: {
        role: "warning",
        title: "Sync failed",
        body: "The request timed out.",
        onclose: () => {},
        onaction: () => {},
      },
    });

    expect(body).toContain("Sync failed");
    expect(body).toContain(">OK<");
    expect(body).toContain(">Try Again<");
  });

  it("warning role uses the caller's action label", () => {
    const { body } = render(Modal, {
      props: {
        role: "warning",
        title: "Sync failed",
        body: "The request timed out.",
        actionLabel: "Retry now",
        onclose: vi.fn(),
        onaction: vi.fn(),
      },
    });

    expect(body).toContain(">Retry now<");
    expect(body).not.toContain(">Try Again<");
  });

  it("centers title, content, and buttons", () => {
    const { body } = render(Modal, {
      props: { title: "Heads up", body: "Something happened.", onclose: () => {} },
    });

    expect(body).toContain("text-center");
    expect(body).toContain("justify-center");
  });
});
