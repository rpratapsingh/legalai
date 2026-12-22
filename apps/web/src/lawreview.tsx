import {
  type CodeItem,
  type CodeQueue,
  corpus,
  type Me,
  read,
  type ReviewDecision,
  type ReviewDetail,
  type ReviewItem,
  type ReviewQueue,
  type ReviewState,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Fragment, type ReactNode, useEffect, useRef, useState } from "react";
import { caseTitle, citation, day, laterLabel, place } from "./format";
import { codeNames } from "./sections";
import { Person } from "./shell";
import { Button, Eyebrow, Label, Mark, ErrorNote, TriangleAlert, Waiting } from "./ui";

type Case = ReviewItem["cited"];
const named = (c: Case) => `${caseTitle(c.title)}, ${citation(c.citations[0] ?? "")}`;
const about = (c: Case) => `${day(c.decided)} · ${c.benchSize} ${c.benchSize === 1 ? "judge" : "judges"}`;
const tabs: { state: ReviewState; name: string }[] = [
  { state: "open", name: "To review" },
  { state: "confirmed", name: "Confirmed" },
  { state: "rejected", name: "Rejected" },
];
const said: Record<ReviewState, string> = { confirmed: "Confirmed", rejected: "Rejected", open: "Opened again" };

/** One kind of thing to review. All kinds share the queue, the keys and undo. */
interface Lane<I extends { id: string; state: ReviewState }> {
  key: string;
  name: string;
  list: (state: ReviewState) => Promise<{ items: I[]; open: number; confirmed: number; rejected: number }>;
  decide: (id: string, body: { decision: ReviewState; note?: string }) => Promise<unknown>;
  title: (i: I) => string;
  line: (i: I) => string;
  entry: (i: I) => ReactNode;
}

const later: Lane<ReviewItem> = {
  key: "later",
  name: "Later treatment",
  list: (state): Promise<ReviewQueue> => read(corpus.GET("/v1/law-review", { params: { query: { state } } })),
  decide: (itemId, body) => read(corpus.POST("/v1/law-review/{itemId}", { params: { path: { itemId } }, body })),
  title: (i) => caseTitle(i.cited.title),
  line: (i) => `${laterLabel(i.kind, true)} · cited by ${i.timesCited.toLocaleString("en-IN")}`,
  entry: (i) => <Entry item={i} />,
};

const kinds: Record<CodeItem["kind"], string> = {
  rule: "Rule on older cases",
  same: "Same",
  changed: "Changed",
  split: "Split",
  merged: "Merged",
  dropped: "Dropped",
  new: "New",
};
const side = (s: CodeItem["old"]) => `${codeNames[s.code]}${s.section && ` ${s.section}`}`;
const rows: Lane<CodeItem> = {
  key: "codes",
  name: "Criminal codes",
  list: (state): Promise<CodeQueue> => read(corpus.GET("/v1/law-review-codes", { params: { query: { state } } })),
  decide: (itemId, body) => read(corpus.POST("/v1/law-review-codes/{itemId}", { params: { path: { itemId } }, body })),
  title: (i) =>
    i.kind === "dropped"
      ? `${side(i.old)}, dropped`
      : i.kind === "new"
        ? `${side(i.new)}, new`
        : `${side(i.old)} to ${side(i.new)}`,
  line: (i) => (i.kind === "rule" ? kinds.rule : `${kinds[i.kind]} · ${i.topic}`),
  entry: (i) => <CodeEntry item={i} />,
};

/** Where our own lawyers check public law for every firm. */
export function LawReview({ me }: { me: Me }) {
  const [codes, setCodes] = useState(false);
  const pick = (
    <div className="flex gap-1 px-3 pb-3" role="group" aria-label="What to review">
      {[later, rows].map((l) => {
        const on = (l === rows) === codes;
        return (
          <button
            key={l.key}
            type="button"
            aria-pressed={on}
            onClick={() => setCodes(l === rows)}
            className={`cursor-pointer rounded border px-2.5 py-1 text-[13px] ${on ? "border-ink bg-page font-medium text-ink" : "border-line bg-page text-soft hover:bg-side"}`}
          >
            {l.name}
          </button>
        );
      })}
    </div>
  );
  return codes ? (
    <Desk key="codes" me={me} lane={rows} pick={pick} />
  ) : (
    <Desk key="later" me={me} lane={later} pick={pick} />
  );
}

function Desk<I extends { id: string; state: ReviewState }>({
  me,
  lane,
  pick,
}: {
  me: Me;
  lane: Lane<I>;
  pick: ReactNode;
}) {
  const queries = useQueryClient();
  const [state, setState] = useState<ReviewState>("open");
  const [picked, setPicked] = useState<string>();
  const [last, setLast] = useState<{ item: I; to: ReviewState }>();
  const [note, setNote] = useState("");
  const queue = useQuery({ queryKey: ["review", lane.key, state], queryFn: () => lane.list(state) });
  const items = queue.data?.items ?? [];
  const at = Math.max(
    items.findIndex((i) => i.id === picked),
    0,
  );
  const item = items[at];
  const go = (by: number) => {
    const next = items[Math.min(Math.max(at + by, 0), items.length - 1)];
    if (next) {
      setPicked(next.id);
      setNote("");
    }
  };
  const decide = useMutation({
    mutationFn: ({ item: i, to, note: why }: { item: I; to: ReviewState; note?: string; back?: boolean }) =>
      lane.decide(i.id, { decision: to, note: why }),
    onSuccess: async (_, { item: i, to, back }) => {
      setLast(back ? undefined : { item: i, to });
      setNote("");
      setPicked(back ? i.id : (items[at + 1]?.id ?? items[at - 1]?.id));
      if (back) setState(i.state);
      await queries.invalidateQueries({ queryKey: ["review"] });
      await queries.invalidateQueries({ queryKey: ["review-item", i.id] });
    },
  });
  const act = (to: ReviewState) => {
    if (item && item.state !== to && !decide.isPending) decide.mutate({ item, to, note: note.trim() });
  };
  const undo = () => {
    if (last && !decide.isPending) {
      decide.mutate({ item: last.item, to: last.item.state, back: true });
    }
  };
  const keys = useRef<(e: KeyboardEvent) => void>(() => undefined);
  keys.current = (e) => {
    if (e.metaKey || e.ctrlKey || e.altKey || (e.target as Element).closest?.("input, textarea, select")) return;
    const what = { c: () => act("confirmed"), r: () => act("rejected"), j: () => go(1), k: () => go(-1), u: undo }[
      e.key
    ];
    if (what) {
      e.preventDefault();
      what();
    }
  };
  useEffect(() => {
    const on = (e: KeyboardEvent) => keys.current(e);
    window.addEventListener("keydown", on);
    return () => window.removeEventListener("keydown", on);
  }, []);
  return (
    <div className="flex h-screen max-md:flex-col">
      <nav
        aria-label="Review queue"
        className="flex w-[320px] shrink-0 flex-col border-r border-line max-md:h-[40vh] max-md:w-full max-md:border-b"
      >
        <p className="m-0 flex items-center gap-2.5 px-3.5 py-3.5 text-[15px] font-semibold">
          <Mark />
          legalAI<span className="font-normal text-soft">Law review</span>
        </p>
        {pick}
        <div className="flex gap-4 border-y border-line px-3.5 text-[13px]">
          {tabs.map((t) => (
            <button
              key={t.state}
              type="button"
              aria-pressed={t.state === state}
              onClick={() => {
                setState(t.state);
                setPicked(undefined);
              }}
              className={`-mb-px cursor-pointer border-0 border-b-2 bg-transparent px-0 py-2 ${t.state === state ? "border-b-accent font-medium text-ink" : "border-b-transparent text-soft"}`}
            >
              {t.name}
              {queue.data && <span className="ml-1 text-soft">{queue.data[t.state].toLocaleString("en-IN")}</span>}
            </button>
          ))}
        </div>
        <ul className="m-0 min-h-0 flex-1 list-none overflow-y-auto p-0">
          {items.map((i) => (
            <li key={i.id} className="border-b border-line">
              <button
                type="button"
                aria-current={i.id === item?.id ? "true" : undefined}
                onClick={() => {
                  setPicked(i.id);
                  setNote("");
                }}
                className={`block w-full cursor-pointer border-0 border-l-2 px-3 py-2 text-left text-[13px] hover:bg-side ${i.id === item?.id ? "border-l-accent bg-side" : "border-l-transparent bg-transparent"}`}
              >
                <span className="line-clamp-2 font-medium">{lane.title(i)}</span>
                <span className="line-clamp-2 text-xs text-soft">{lane.line(i)}</span>
              </button>
            </li>
          ))}
        </ul>
        <Person me={me} />
      </nav>
      <main className="flex min-w-0 flex-1 flex-col">
        {queue.isPending && (
          <div className="p-8">
            <Waiting>Loading the queue…</Waiting>
          </div>
        )}
        {queue.error && (
          <div className="p-8">
            <ErrorNote error={queue.error} retry={() => void queue.refetch()} />
          </div>
        )}
        {queue.data && !item && (
          <p className="p-8 text-soft">{state === "open" ? "Nothing is waiting for review." : "Nothing here yet."}</p>
        )}
        {item && <Fragment key={item.id}>{lane.entry(item)}</Fragment>}
        {(item || last) && (
          <div className="border-t border-line px-5 py-3 md:px-8">
            {decide.error && <ErrorNote error={decide.error} />}
            <div className="flex flex-wrap items-center gap-2">
              {item && (
                <>
                  <input
                    aria-label="Note (optional)"
                    placeholder="Note (optional)"
                    maxLength={2000}
                    value={note}
                    onChange={(e) => setNote(e.target.value)}
                    className="min-w-[180px] flex-1 rounded border border-line bg-page px-3 py-1.5 text-[13px] text-ink"
                  />
                  {item.state !== "confirmed" && (
                    <Button disabled={decide.isPending} onClick={() => act("confirmed")}>
                      Confirm <Key k="C" />
                    </Button>
                  )}
                  {item.state !== "rejected" && (
                    <Button quiet disabled={decide.isPending} onClick={() => act("rejected")}>
                      Reject <Key k="R" />
                    </Button>
                  )}
                  {item.state !== "open" && (
                    <Button quiet disabled={decide.isPending} onClick={() => act("open")}>
                      Open again
                    </Button>
                  )}
                  <Button quiet onClick={() => go(1)}>
                    Skip <Key k="J" />
                  </Button>
                </>
              )}
            </div>
            <p role="status" className="m-0 mt-2 min-h-5 text-[13px] text-soft">
              {last && (
                <>
                  {said[last.to]}: {lane.title(last.item)}{" "}
                  <button
                    type="button"
                    onClick={undo}
                    className="ml-2 cursor-pointer border-0 bg-transparent p-0 text-ink underline"
                  >
                    Undo
                  </button>{" "}
                  <Key k="U" />
                </>
              )}
            </p>
          </div>
        )}
      </main>
    </div>
  );
}

const Key = ({ k }: { k: string }) => (
  <kbd aria-hidden="true" className="rounded border border-current px-1 font-sans text-[10px] opacity-60">
    {k}
  </kbd>
);

/** The passage with the sentence marked, when it is there word for word. */
function Marked({ text, words }: { text: string; words: string }) {
  const at = text.indexOf(words);
  if (at < 0) return <>{text}</>;
  return (
    <>
      {text.slice(0, at)}
      <mark className="bg-transparent font-semibold text-ink underline decoration-accent underline-offset-4">
        {words}
      </mark>
      {text.slice(at + words.length)}
    </>
  );
}

/** One claim, with the words it rests on in their place. */
function Entry({ item }: { item: ReviewItem }) {
  const detail = useQuery<ReviewDetail>({
    queryKey: ["review-item", item.id],
    queryFn: () => read(corpus.GET("/v1/law-review/{itemId}", { params: { path: { itemId: item.id } } })),
  });
  const by = item.by ?? item.foundIn;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-5 py-6 md:px-8">
      <div className="mx-auto max-w-[860px]">
        <h1 className="m-0 text-xl font-semibold tracking-tight">
          Was this judgment {laterLabel(item.kind, true).toLowerCase()}?
        </h1>
        <div className="mt-4 grid gap-4 md:grid-cols-2">
          <section className="rounded border border-line p-4">
            <Eyebrow>Earlier judgment</Eyebrow>
            <p className="mt-1 mb-0 font-medium">{named(item.cited)}</p>
            <p className="m-0 text-[13px] text-soft">
              {about(item.cited)} · cited by {item.timesCited.toLocaleString("en-IN")}
            </p>
          </section>
          <section className="rounded border border-line p-4">
            <Eyebrow>{item.by ? "Later judgment" : "Noted in, without saying by whom"}</Eyebrow>
            <p className="mt-1 mb-0 font-medium">{named(by)}</p>
            <p className="m-0 text-[13px] text-soft">{about(by)}</p>
          </section>
        </div>
        {item.smallerBench && (
          <p className="mt-3 mb-0 flex items-center gap-1.5 text-warn">
            <TriangleAlert size={14} aria-hidden />
            The later bench was smaller, so it may not have had the power to do this.
          </p>
        )}
        {detail.isPending && <Waiting>Opening the text…</Waiting>}
        {detail.error && <ErrorNote error={detail.error} retry={() => void detail.refetch()} />}
        {detail.data && (
          <>
            <Eyebrow className="mt-6">The words it rests on</Eyebrow>
            <blockquote className="mx-0 mt-2 mb-0 border-l-2 border-act pl-3 text-[15px]">
              “{detail.data.sentence}”
            </blockquote>
            {item.by && named(item.by) !== named(item.foundIn) && (
              <p className="mt-1 mb-0 text-[13px] text-soft">Written in {named(item.foundIn)}</p>
            )}
            <Eyebrow className="mt-6">In its place</Eyebrow>
            {detail.data.passages.map((p) => (
              <section
                key={`${p.paragraph}-${p.page}-${p.text.slice(0, 20)}`}
                className={p.found ? "my-3 bg-side px-3 py-2" : "my-3 px-3 text-soft"}
              >
                <p className="m-0 mb-1 text-xs">{place(p)}</p>
                <p className="m-0 wrap-anywhere">
                  {p.found ? <Marked text={p.text} words={detail.data.sentence} /> : p.text}
                </p>
              </section>
            ))}
            <History all={detail.data.history} />
          </>
        )}
      </div>
    </div>
  );
}

function History({ all }: { all: ReviewDecision[] }) {
  if (!all.length) return null;
  return (
    <>
      <Eyebrow className="mt-6">Decisions so far</Eyebrow>
      <ul className="mt-2 list-none p-0 text-[13px]">
        {all.map((h) => (
          <li key={h.at} className="border-t border-line py-2">
            <Label look={h.decision === "confirmed" ? "ok" : h.decision === "rejected" ? "gap" : "plain"}>
              {said[h.decision]}
            </Label>{" "}
            <span className="text-soft">
              by {h.mine ? "you" : "another reviewer"}, {day(h.at)}
            </span>
            {h.note && <p className="m-0 mt-1">{h.note}</p>}
          </li>
        ))}
      </ul>
    </>
  );
}

const asks: Record<CodeItem["kind"], string> = {
  rule: "Is this rule right?",
  same: "Did this section stay the same?",
  changed: "Did this section change like this?",
  split: "Did part of this section go here?",
  merged: "Was this section merged here?",
  dropped: "Was this section dropped?",
  new: "Is this section new?",
};

/** One row of the criminal codes. Only numbers and our own words: the text of the Acts is read at its source. */
function CodeEntry({ item }: { item: CodeItem }) {
  const history = useQuery({
    queryKey: ["review-item", item.id],
    queryFn: () => read(corpus.GET("/v1/law-review-codes/{itemId}", { params: { path: { itemId: item.id } } })),
  });
  const box = (name: string, s: CodeItem["old"], none: string) => (
    <section className="rounded border border-line p-4">
      <Eyebrow>{name}</Eyebrow>
      <p className="mt-1 mb-0 font-medium">{s.section ? `Section ${s.section} ${codeNames[s.code]}` : none}</p>
      {s.section && (
        <p className="m-0 text-[13px] text-soft">
          {/^https:/.test(s.source) ? (
            <a href={`${s.source}#page=${s.page}`} target="_blank" rel="noreferrer" className="text-ink">
              Official text
            </a>
          ) : (
            s.source
          )}
          , page {s.page}
        </p>
      )}
      {name === "Old code" && item.oldEdition && s.section && (
        <p className="m-0 text-[13px] text-soft">{item.oldEdition}</p>
      )}
    </section>
  );
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-5 py-6 md:px-8">
      <div className="mx-auto max-w-[860px]">
        <h1 className="m-0 text-xl font-semibold tracking-tight">{asks[item.kind]}</h1>
        {item.kind === "rule" ? (
          <>
            <p className="mt-1 mb-0 text-soft">
              {codeNames[item.old.code]} to {codeNames[item.new.code]} · {item.topic}
            </p>
            <blockquote className="mx-0 mt-4 mb-0 border-l-2 border-act pl-3 text-[15px]">{item.note}</blockquote>
            <p className="mt-2 mb-0 text-[13px] text-soft">It rests on {item.new.source}.</p>
          </>
        ) : (
          <>
            <p className="mt-1 mb-0 text-soft">{item.topic}</p>
            <div className="mt-4 grid gap-4 md:grid-cols-2">
              {box("Old code", item.old, "No such section")}
              {box("New code", item.new, "Nothing replaced it")}
            </div>
            {item.note && (
              <>
                <Eyebrow className="mt-6">What changed</Eyebrow>
                <p className="mt-1 mb-0 text-[15px]">{item.note}</p>
              </>
            )}
          </>
        )}
        {history.error && <ErrorNote error={history.error} retry={() => void history.refetch()} />}
        {history.data && <History all={history.data.history} />}
      </div>
    </div>
  );
}
