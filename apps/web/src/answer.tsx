import type {
  AnswerTable,
  Calculation,
  Confidence as Sure,
  Paragraph as Point,
  Question,
  Source,
} from "@legalai/api-client";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { caseTitle, citation, day, laterMark, place } from "./format";
import { useMatters } from "./data";
import { MatterName } from "./twomatters";
import { Button, Eyebrow, Label, TriangleAlert } from "./ui";

/** Why a lawyer should look at something first. */
export function Warning({ text }: { text?: string }) {
  return text ? (
    <p className="m-0 mt-1 flex items-start gap-1.5 text-[13px] font-medium text-warn">
      <TriangleAlert size={14} className="mt-0.5 shrink-0" aria-hidden />
      {text}
    </p>
  ) : null;
}

const named = (s: Source) =>
  s.kind === "act"
    ? `${s.title}, as on ${day(s.decided)}`
    : s.kind === "file"
      ? `${s.title}, ${place(s)}`
      : `${caseTitle(s.title)}, ${citation(s.citations[0] ?? "")}, ${place(s)}`;

export function SourceButton({ s, onOpen }: { s: Source; onOpen: (s: Source) => void }) {
  return (
    <button
      type="button"
      onClick={() => onOpen(s)}
      className="cursor-pointer rounded border border-line bg-page px-2 py-1 text-left text-xs text-ink hover:bg-side"
    >
      {named(s)}
      {s.matterId && (
        <span className="block text-soft">
          <MatterName id={s.matterId} />
        </span>
      )}
      {laterMark(s.later) && (
        <span
          className={s.later?.checked ? "mt-1 flex items-center gap-1 font-medium text-warn" : "mt-1 block text-soft"}
        >
          {s.later?.checked && <TriangleAlert size={12} aria-hidden />}
          {laterMark(s.later)}
        </span>
      )}
    </button>
  );
}

export const Sources = ({ all, onSource }: { all: Source[]; onSource: (s: Source) => void }) => (
  <ul className="mt-2 flex list-none flex-wrap gap-2 p-0">
    {all.map((s) => (
      <li key={s.passageId}>
        <SourceButton s={s} onOpen={onSource} />
      </li>
    ))}
  </ul>
);

/** A cell or a figure names its source by number: its place in the list below it. */
function Ref({ n, all, onSource }: { n: number; all: Source[]; onSource: (s: Source) => void }) {
  const s = all[n - 1];
  return s ? (
    <button
      type="button"
      aria-label={`Source: ${named(s)}`}
      title={named(s)}
      onClick={() => onSource(s)}
      className="ml-1 cursor-pointer rounded border-0 bg-transparent p-0 text-xs text-soft underline hover:text-ink"
    >
      [{n}]
    </button>
  ) : null;
}

const Doubt = ({ text }: { text?: string }) =>
  text ? (
    <span title={text} className="ml-1 inline-block align-[-2px] text-warn">
      <TriangleAlert size={13} aria-hidden />
      <span className="sr-only">Look at this first: {text}</span>
    </span>
  ) : null;

function Worked({ c, p, onSource }: { c: Calculation; p: Point; onSource: (s: Source) => void }) {
  return (
    <div className="rounded border border-line px-4 py-3">
      <p className="m-0">
        {c.label}: <strong className={p.warning ? "font-semibold text-warn" : "font-semibold"}>{c.result}</strong>
      </p>
      <Warning text={p.warning} />
      <p className="m-0 mt-2 text-[13px] tabular-nums">{c.working}</p>
      <ul className="m-0 mt-2 list-none p-0 text-[13px] text-soft">
        {c.figures.map((f, i) => (
          <li key={i}>
            {f.what ? `${f.what}: ` : ""}
            {f.written}
            <Ref n={f.source} all={p.sources} onSource={onSource} />
            <Doubt text={f.warning} />
          </li>
        ))}
      </ul>
      <p className="m-0 mt-2 text-xs text-soft">
        {[...c.notes, "Worked out by legalAI's own code, not by the AI."].join(" ")}
      </p>
    </div>
  );
}

function Rows({ t, p, onSource }: { t: AnswerTable; p: Point; onSource: (s: Source) => void }) {
  return (
    <>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-sm">
          {t.title && <caption className="mb-1 text-left font-medium">{t.title}</caption>}
          <thead>
            <tr>
              {t.columns.map((c) => (
                <th key={c} scope="col" className="border-b border-line py-1.5 pr-4 text-left text-xs text-soft">
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {t.rows.map((row, i) => (
              <tr key={i}>
                {row.map((c, j) => (
                  <td key={j} className="border-b border-line py-1.5 pr-4 align-top tabular-nums">
                    {c.text || <span className="text-soft">No source found</span>}
                    <Ref n={c.source} all={p.sources} onSource={onSource} />
                    <Doubt text={c.warning} />
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
          {t.total && (
            <tfoot>
              <tr>
                {t.columns.map((c, j) => (
                  <td key={c} className="py-1.5 pr-4 font-semibold tabular-nums">
                    {j + 1 === t.total?.column ? (
                      <>
                        <span className="sr-only">Total: </span>
                        {t.total.result}
                        <Doubt text={t.total.warning} />
                      </>
                    ) : j === 0 ? (
                      "Total"
                    ) : null}
                  </td>
                ))}
              </tr>
            </tfoot>
          )}
        </table>
      </div>
      {t.total && <p className="m-0 mt-1 text-xs text-soft">Added up by legalAI&apos;s own code, not by the AI.</p>}
      <Warning text={p.warning} />
    </>
  );
}

const headings = { conclusion: "Conclusion", next_steps: "Next steps", not_settled: "Not settled" };

/** The conclusion first, then the points without a heading, then what is left to do and to settle. */
const inOrder = (all: Point[]) =>
  (["conclusion", undefined, "next_steps", "not_settled"] as const)
    .map((section) => ({ section, points: all.filter((p) => p.section === section) }))
    .filter((g) => g.points.length > 0);

/** Checked paragraphs, sums and tables, each with the sources it rests on. */
export function Paragraphs({ all, onSource }: { all: Point[]; onSource: (s: Source) => void }) {
  return inOrder(all).map(({ section, points }) => (
    <section key={section ?? "points"} aria-label={section && headings[section]}>
      {section && (
        <Eyebrow as="h3" className="mb-2">
          {headings[section]}
        </Eyebrow>
      )}
      {points.map((p) => (
        <div key={p.number} className="mb-4">
          {p.calculation ? (
            <Worked c={p.calculation} p={p} onSource={onSource} />
          ) : p.table ? (
            <Rows t={p.table} p={p} onSource={onSource} />
          ) : (
            <>
              <p className="m-0">{p.text}</p>
              <Warning text={p.warning} />
            </>
          )}
          <Sources all={p.sources} onSource={onSource} />
        </div>
      ))}
    </section>
  ));
}

const reasons: Record<Sure["reasons"][number], string> = {
  no_quote: "A point has no word-for-word quote from its source.",
  look_first: "A point is marked for you to look at first.",
  removed: "A point was removed because it failed a check.",
  later_treatment: "A judgment may have been treated badly later, or that could not be checked.",
  exact_words_only: "Only exact words were searched.",
};
const levels = {
  high: { look: "ok", words: "High confidence" },
  medium: { look: "open", words: "Medium confidence" },
  low: { look: "warn", words: "Low confidence" },
} as const;

/** How well the points are backed. It never says that the answer is right. */
export function Confidence({ of }: { of: Sure }) {
  return (
    <details className="text-[13px]">
      <summary className="cursor-pointer">
        <Label look={levels[of.level].look}>{levels[of.level].words}</Label>
      </summary>
      <div className="mt-2 pl-5 text-soft">
        {of.reasons.length === 0 ? (
          <p className="m-0">Every point quotes its source word for word and passed every check.</p>
        ) : (
          <ul className="m-0 p-0">
            {of.reasons.map((r) => (
              <li key={r}>{reasons[r]}</li>
            ))}
          </ul>
        )}
        <p className="m-0 mt-1">
          Our code works this out from the checks. It says how well the points are backed, not that the answer is right.
        </p>
      </div>
    </details>
  );
}

const looked = { both: "the case files and the law", files: "the case files only", law: "the law only" };
const lookedInBoth = { ...looked, both: "the files of both matters and the law", files: "the files of both matters" };
const count = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

/** The steps behind an answer: what was searched, read, checked and left out. */
export function HowItGotThere({ q, onSource }: { q: Question; onSource: (s: Source) => void }) {
  if (q.sourcesRead.length === 0) return null;
  const sums = q.paragraphs.filter((p) => p.calculation || p.table?.total).length;
  return (
    <details className="text-[13px]">
      <summary className="cursor-pointer text-soft hover:text-ink">How it got there</summary>
      <ol className="m-0 mt-2 grid gap-1 pl-5 text-soft">
        <li>
          Searched {(q.secondMatterId ? lookedInBoth : looked)[q.lookIn]}
          {q.fileIds.length > 0 &&
            `, reading only the ${count(q.fileIds.length, "file")} you chose${q.secondMatterId ? " of this matter" : ""}`}
          .
        </li>
        {q.skill && <li>Followed the skill “{q.skill.name}”.</li>}
        {q.facts > 0 && <li>Took {count(q.facts, "saved case fact")} into account.</li>}
        {q.fromFacts && <li>Those facts cover the question, so it read only the pages behind them.</li>}
        {q.readThreads.map((t) => (
          <li key={t.id}>
            {t.answers > 0
              ? `Took ${count(t.answers, "earlier answer")} in “${t.title}” into account, and read the sources behind them again.`
              : `Found no quick answer in “${t.title}”. “Work through it” also reads the longer work there.`}
          </li>
        ))}
        <li>
          Read {count(q.sourcesRead.length, "passage")}:
          <Sources all={q.sourcesRead} onSource={onSource} />
        </li>
        <li>
          Wrote the answer{q.retried ? ", and once more because the first try failed its checks" : ""}. Checked each
          point against its source.
        </li>
        {sums > 0 && <li>Our code worked out {count(sums, "sum")}.</li>}
        <li>
          {count(q.paragraphs.length, "point")} shown, {q.removed} removed.
          {q.removedWhy.length > 0 && (
            <ul className="m-0 pl-5">
              {q.removedWhy.map((r) => (
                <li key={r.why}>
                  {r.points} removed: {r.why}.
                </li>
              ))}
            </ul>
          )}
        </li>
      </ol>
    </details>
  );
}

/** The answer in plain words with its sources, to paste into a note or a letter. */
export function asText(q: Question, matters: { id: string; name: string }[] = []) {
  const from = (s: Source) => {
    const matter = s.matterId && matters.find((m) => m.id === s.matterId);
    return matter ? `${named(s)}, in the matter ${matter.name}` : named(s);
  };
  const parts = inOrder(q.paragraphs).map(({ section, points }) =>
    [
      ...(section ? [headings[section]] : []),
      ...points.map((p) =>
        [
          p.text,
          ...(p.warning ? [`Look at this first: ${p.warning}`] : []),
          `[${p.sources.map(from).join("; ")}]`,
        ].join("\n"),
      ),
    ].join("\n\n"),
  );
  return [q.text, ...parts].join("\n\n");
}

/** Two matters can hold files of the same name, so their names are copied with it. */
const CopyOfTwo = ({ q }: { q: Question }) => <CopyText text={asText(q, useMatters().data)} />;
export const CopyAnswer = ({ q }: { q: Question }) =>
  q.secondMatterId ? <CopyOfTwo q={q} /> : <CopyText text={asText(q)} />;

function CopyText({ text }: { text: string }) {
  const [copied, setCopied] = useState<"yes" | "failed">();
  const copy = () =>
    navigator.clipboard.writeText(text).then(
      () => setCopied("yes"),
      () => setCopied("failed"),
    );
  return (
    <span className="flex items-center gap-2 text-[13px]">
      <Button quiet onClick={() => void copy()}>
        Copy
      </Button>
      <span role="status" className="text-soft">
        {copied === "yes" ? "Copied with its sources." : copied === "failed" ? "Your browser did not allow it." : ""}
      </span>
    </span>
  );
}

export function AskNext({ all, busy, onAsk }: { all: string[]; busy: boolean; onAsk: (text: string) => void }) {
  if (all.length === 0) return null;
  return (
    <section aria-label="Ask next" className="mt-4">
      <Eyebrow as="h3" className="mb-2">
        Ask next
      </Eyebrow>
      <ul className="m-0 grid list-none justify-items-start gap-2 p-0">
        {all.map((text) => (
          <li key={text}>
            <button
              type="button"
              disabled={busy}
              onClick={() => onAsk(text)}
              className="cursor-pointer rounded border border-line bg-page px-3 py-1.5 text-left text-sm text-ink hover:bg-side disabled:cursor-default disabled:opacity-50"
            >
              {text}
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

const longest = 600;

/** Words picked in an answer can be asked about, or called wrong. Both only fill the
 *  reply box, so the lawyer finishes the sentence. */
export function PickWords({ onPick, children }: { onPick: (text: string) => void; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const [picked, setPicked] = useState<{ words: string; x: number; y: number }>();
  useEffect(() => {
    const look = () => {
      const s = document.getSelection();
      const words = s?.toString().replace(/\s+/g, " ").trim() ?? "";
      const inside = !!s && s.rangeCount > 0 && !!box.current?.contains(s.getRangeAt(0).commonAncestorContainer);
      if (!inside || words.length < 3) return setPicked(undefined);
      const at = s.getRangeAt(0).getBoundingClientRect?.();
      setPicked({
        words: words.length > longest ? `${words.slice(0, longest)}…` : words,
        x: Math.min(at?.left ?? 0, window.innerWidth - 300),
        y: Math.min((at?.bottom ?? 0) + 6, window.innerHeight - 60),
      });
    };
    const away = () => setPicked(undefined); // the words have moved
    document.addEventListener("selectionchange", look);
    document.addEventListener("scroll", away, true);
    return () => {
      document.removeEventListener("selectionchange", look);
      document.removeEventListener("scroll", away, true);
    };
  }, []);
  const use = (text: string) => {
    document.getSelection()?.removeAllRanges();
    setPicked(undefined);
    onPick(text);
  };
  return (
    <div ref={box}>
      {children}
      {picked && (
        <div
          role="toolbar"
          aria-label="Selected words"
          style={{ left: Math.max(picked.x, 8), top: picked.y }}
          className="fixed z-20 flex gap-1 rounded border border-line bg-page p-1 shadow-sm"
          onMouseDown={(e) => e.preventDefault()} // keeps the words selected
        >
          <Button quiet onClick={() => use(`About “${picked.words}”: `)}>
            Ask about this
          </Button>
          <Button
            quiet
            onClick={() =>
              use(`This looks wrong: “${picked.words}” Check it against the sources. What I think is wrong: `)
            }
          >
            Say what&apos;s wrong
          </Button>
        </div>
      )}
    </div>
  );
}
