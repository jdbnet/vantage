type Flush = (callback?: () => void, ...rest: unknown[]) => void;

/**
 * Reports when a Guacamole display stops drawing. Frames are drawn strictly in
 * order, so one image that never decodes holds back every later frame while the
 * connection itself stays healthy and no error is raised.
 *
 * A frame that is still waiting after two checks in a row, with nothing drawn
 * between them, counts as stalled. Returns a function that stops watching.
 */
export function watchDisplayStall(
  display: unknown,
  onChange: (stalled: boolean) => void,
  intervalMs = 5000,
): () => void {
  const target = display as { flush: Flush };
  const flush = target.flush.bind(target);
  let queued = 0;
  let drawn = 0;
  let lastDrawn = 0;
  let waiting = 0;
  let stalled = false;

  target.flush = (callback, ...rest) => {
    queued++;
    flush(
      () => {
        drawn++;
        callback?.();
      },
      ...rest,
    );
  };

  const timer = setInterval(() => {
    waiting = queued > drawn && drawn === lastDrawn ? waiting + 1 : 0;
    lastDrawn = drawn;
    if (stalled !== waiting >= 2) {
      stalled = !stalled;
      onChange(stalled);
    }
  }, intervalMs);

  return () => clearInterval(timer);
}
