// A stand-in for Word, for tests and for `make dev`. It is never part of a build.
//
// It is as strict as Word where we could go wrong: nothing can be read before it was
// asked for and fetched with sync(), and changes are marked only while tracking is on.
type Kind = "same" | "in" | "out";
type Run = { kind: Kind; text: string };
export type StandinParagraph = Run[];

const text = (runs: Run[], not: Kind) =>
  runs
    .filter((r) => r.kind !== not)
    .map((r) => r.text)
    .join("");

export class Standin {
  doc: StandinParagraph[];
  mode = "Off";
  selected = -1;
  syncs = 0;
  /** Lets a test change the document at a moment of its choosing. */
  onSync?: (n: number) => void;
  onChange?: () => void;
  constructor(lines: string[]) {
    this.doc = lines.map((l) => [{ kind: "same", text: l }]);
  }
  now() {
    return this.doc.map((p) => text(p, "out"));
  }
  before() {
    return this.doc.filter((p) => p.some((r) => r.kind !== "in")).map((p) => text(p, "in"));
  }
  marks() {
    return this.doc.map((p) =>
      p.map((r) => (r.kind === "same" ? r.text : r.kind === "in" ? `[+${r.text}+]` : `[-${r.text}-]`)).join(""),
    );
  }

  replace(p: StandinParagraph, start: number, end: number, words: string) {
    // places count what is not deleted
    const next: Run[] = [];
    let at = 0,
      put = false;
    const add = () => {
      if (!put && words) next.push({ kind: this.mode === "TrackAll" ? "in" : "same", text: words });
      put = true;
    };
    for (const r of p) {
      if (r.kind === "out") {
        next.push(r);
        continue;
      }
      const a = Math.max(0, Math.min(r.text.length, start - at)),
        b = Math.max(a, Math.min(r.text.length, end - at));
      if (a > 0) next.push({ ...r, text: r.text.slice(0, a) });
      if (b > a && this.mode === "TrackAll" && r.kind === "same") next.push({ kind: "out", text: r.text.slice(a, b) });
      at += r.text.length;
      if (at >= end) add();
      if (b < r.text.length) next.push({ ...r, text: r.text.slice(b) });
    }
    add();
    p.splice(0, p.length, ...next);
  }
}

export function install(w: Standin, sets = ["1.1", "1.2", "1.3", "1.4"]) {
  const sleep = () => new Promise<void>((r) => setTimeout(r, 0));
  const run = async <T>(work: (c: unknown) => Promise<T>): Promise<T> => {
    let queue: (() => void)[] = [];
    const later = (f: () => void) => void queue.push(f);
    const fetched = <V>(what: string) => {
      let ready = false,
        value: V;
      return {
        set: (v: V) => {
          ready = true;
          value = v;
        },
        get: () => {
          if (!ready) throw new Error(`PropertyNotLoaded: ${what}`);
          return value;
        },
      };
    };
    const result = <V>(f: () => V) => {
      const box = fetched<V>("value");
      later(() => box.set(f()));
      return {
        get value() {
          return box.get();
        },
      };
    };
    const range = (p: StandinParagraph, where: () => [number, number]) => {
      const words = fetched<string>("text");
      return {
        p,
        where,
        load: () => later(() => words.set(text(p, "out").slice(...where()))),
        get text() {
          return words.get();
        },
        expandTo: (o: { p: StandinParagraph; where: () => [number, number] }) =>
          range(p, () => [Math.min(where()[0], o.where()[0]), Math.max(where()[1], o.where()[1])]),
        insertText: (s: string, how: string) => {
          if (how !== "Replace") throw new Error("not in the stand-in");
          later(() => {
            w.replace(p, ...where(), s);
            w.onChange?.();
          });
        },
      };
    };
    const paragraph = (find: () => StandinParagraph): unknown => ({
      getReviewedText: (v: string) => result(() => text(find(), v === "Original" ? "in" : "out")),
      select: () =>
        later(() => {
          w.selected = w.doc.indexOf(find());
          w.onChange?.();
        }),
      insertParagraph: (s: string) => {
        const made: StandinParagraph = [];
        later(() => {
          made.push({ kind: w.mode === "TrackAll" ? "in" : "same", text: s });
          w.doc.splice(w.doc.indexOf(find()) + 1, 0, made);
          w.onChange?.();
        });
        return paragraph(() => made);
      },
      search: (s: string) => {
        if (s.length > 255) throw new Error("SearchStringInvalidOrTooLong");
        // biome-ignore lint/suspicious/noControlCharactersInRegex: a NUL keeps an escaped ^ apart while the others are read, as Word does
        const items = fetched<unknown[]>("items"),
          words = s
            .replace(/\^\^/g, "\u0000")
            .replace(/\^t/g, "\t")
            .replace(/\^l/g, "\n")
            // biome-ignore lint/suspicious/noControlCharactersInRegex: the NUL set a few lines up, turned back into ^
            .replace(/\u0000/g, "^");
        return {
          load: () =>
            later(() => {
              const p = find(),
                all = text(p, "out"),
                hits = [];
              for (let i = all.indexOf(words); i >= 0; i = all.indexOf(words, i + words.length)) {
                const a = i;
                hits.push(range(p, () => [a, a + words.length]));
              }
              items.set(hits);
            }),
          get items() {
            return items.get();
          },
        };
      },
    });
    const items = fetched<unknown[]>("items"),
      mode = fetched<string>("changeTrackingMode");
    const context = {
      document: {
        load: () => later(() => mode.set(w.mode)),
        get changeTrackingMode() {
          return mode.get();
        },
        set changeTrackingMode(v: string) {
          later(() => {
            w.mode = v;
          });
        },
        body: {
          paragraphs: {
            load: () => later(() => items.set(w.doc.map((p) => paragraph(() => p)))),
            get items() {
              return items.get();
            },
          },
        },
      },
      sync: async () => {
        await sleep();
        const now = queue;
        queue = [];
        for (const f of now) f();
        w.onSync?.(++w.syncs);
      },
    };
    const out = await work(context);
    await context.sync();
    return out;
  };
  const events: Record<string, (a: unknown) => void> = {};
  const g = globalThis as unknown as { Word: unknown; Office: unknown };
  g.Word = { run };
  g.Office = {
    onReady: async (f?: (i: unknown) => void) => {
      const info = { host: "Word", platform: "OfficeOnline" };
      f?.(info);
      return info;
    },
    EventType: { DialogMessageReceived: "message", DialogEventReceived: "event" },
    AsyncResultStatus: { Succeeded: "succeeded", Failed: "failed" },
    context: {
      document: { url: "supply agreement.docx" },
      requirements: { isSetSupported: (n: string, v: string) => n === "WordApi" && sets.includes(v) },
      ui: {
        displayDialogAsync: (url: string, _: unknown, back: (r: unknown) => void) => {
          // A frame on the page, since some browsers have no pop-ups. Word opens a window of its own.
          const frame = Object.assign(document.createElement("iframe"), { src: url, title: "Sign in" });
          frame.style.cssText =
            "position:fixed;inset:40px auto auto 60px;width:460px;height:560px;border:1px solid #999;background:#fff;box-shadow:0 8px 40px #0004;z-index:9";
          const hear = (e: MessageEvent) => {
            if (e.origin === location.origin && e.source === frame.contentWindow && typeof e.data?.standin === "string")
              events.message?.({ message: e.data.standin, origin: e.origin });
          };
          window.addEventListener("message", hear);
          document.body.append(frame);
          back({
            status: "succeeded",
            value: {
              addEventHandler: (n: string, f: (a: unknown) => void) => {
                events[n] = f;
              },
              close: () => {
                window.removeEventListener("message", hear);
                frame.remove();
              },
            },
          });
        },
        messageParent: (message: string) => window.parent.postMessage({ standin: message }, location.origin),
      },
    },
  };
}
