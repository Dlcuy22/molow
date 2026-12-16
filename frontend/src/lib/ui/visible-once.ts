/**
 * Runs `onVisible` once when `el` approaches the viewport and returns the
 * observer cleanup. Without IntersectionObserver it fires immediately.
 */
export function whenVisible(
  el: Element,
  onVisible: () => void,
  rootMargin = "240px",
): () => void {
  if (typeof IntersectionObserver === "undefined") {
    onVisible();
    return () => {};
  }
  let fired = false;
  const io = new IntersectionObserver(
    (entries) => {
      if (fired || !entries.some((e) => e.isIntersecting)) {
        return;
      }
      fired = true;
      io.disconnect();
      onVisible();
    },
    { rootMargin },
  );
  io.observe(el);

  return () => io.disconnect();
}
