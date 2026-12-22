/** Follows an event stream that must not end by accident.
 *
 * The browser reconnects by itself after a short network drop. But any reply
 * other than 200 on a reconnect, such as a 502 while a service restarts or a
 * 429 from the request limit, closes the stream for good. So when it closes we
 * ask the server why: 401 or 404 means this person may no longer see it, and
 * anything else opens a new stream, waiting a little longer each time.
 *
 * An event that cannot be read is never skipped, because a missing paragraph
 * of an answer would look complete. The stream is opened again, and the server
 * sends from the start; the hooks drop what they already hold by its number. */
export function follow(
  url: () => string,
  events: Record<string, (data: unknown) => void>,
  onLost: () => void,
): () => void {
  let stream: EventSource | undefined,
    timer: ReturnType<typeof setTimeout> | undefined,
    stopped = false,
    wait = 1000,
    unreadable = 0;
  const stop = () => {
    stopped = true;
    stream?.close();
    clearTimeout(timer);
  };
  const lost = () => {
    stop();
    onLost();
  };
  const refused = async (): Promise<boolean> => {
    const ask = new AbortController();
    try {
      const reply = await fetch(url(), { headers: { Accept: "text/event-stream" }, signal: ask.signal });
      return reply.status === 401 || reply.status === 403 || reply.status === 404;
    } catch {
      return false; // offline: try again later
    } finally {
      ask.abort();
    }
  };
  const again = async () => {
    stream?.close();
    if (stopped) return;
    if (await refused()) return lost();
    if (stopped) return;
    timer = setTimeout(open, wait);
    wait = Math.min(wait * 2, 30_000);
  };
  const open = () => {
    if (stopped) return;
    stream = new EventSource(url());
    stream.onopen = () => {
      wait = 1000;
    };
    for (const [name, handle] of Object.entries(events)) {
      stream.addEventListener(name, (e) => {
        try {
          handle(JSON.parse((e as MessageEvent<string>).data));
          unreadable = 0;
        } catch {
          // Three in a row is not a dropped byte: stop rather than loop.
          if (++unreadable >= 3) return lost();
          void again();
        }
      });
    }
    stream.onerror = () => {
      if (stream?.readyState === EventSource.CLOSED) void again();
    };
  };
  open();
  return stop;
}

/** Throws unless value is an object with a number field called number. */
export function numbered<T extends { number: number }>(value: unknown): T {
  if (typeof value !== "object" || value === null || typeof (value as { number?: unknown }).number !== "number") {
    throw new Error("an event without its number");
  }
  return value as T;
}
