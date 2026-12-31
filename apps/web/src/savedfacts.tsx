import {
  agents,
  type Fact,
  type FactAnswer,
  type FactList,
  type Matter,
  type Question,
  read,
  type Settled,
  type Source,
  type Task,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { canEdit } from "./data";
import { day } from "./format";
import { count } from "./sources";
import { MatterName } from "./twomatters";
import { Button, Eyebrow, ErrorNote, Waiting } from "./ui";
import { view } from "./useTask";

/** A fact on its way to being saved. With "existing" it changes one, or saves one the agent proposed. */
export type NewFact = { id: string; text: string; passageIds?: string[]; existing?: boolean };
/** What was saved, and what it took the place of, so it can be undone. */
type Done = { id: string; replaced: Fact[]; unchecked: boolean };
type Choice = "new" | "saved" | "both";

const post = (matterId: string, f: NewFact, settled: Settled) =>
  read<FactAnswer>(
    f.existing
      ? agents.PUT("/v1/facts/{factId}", { params: { path: { factId: f.id } }, body: { text: f.text, settled } })
      : agents.POST("/v1/matters/{matterId}/facts", {
          params: { path: { matterId } },
          body: { id: f.id, text: f.text, passageIds: f.passageIds, settled },
        }),
  );

/** Saves facts one after another. When one disagrees with a saved fact, the lawyer
 *  says which is right before it goes on. */
export function useSaving(matterId: string) {
  const cache = useQueryClient();
  const [clash, setClash] = useState<{ fresh: NewFact; saved: Fact }>();
  const [done, setDone] = useState<Done[]>([]);
  const decide = useRef<(c: Choice) => void>(undefined);
  const refresh = () => cache.invalidateQueries({ queryKey: ["facts", matterId] });
  const save = useMutation({
    mutationFn: async (all: NewFact[]) => {
      const kept: Done[] = [];
      setDone([]);
      try {
        for (const fresh of all) {
          const settled: Settled = [];
          const replaced: Fact[] = [];
          for (;;) {
            const r = await post(matterId, fresh, settled);
            if (r.saved) {
              kept.push({ id: fresh.id, replaced, unchecked: r.unchecked });
              break;
            }
            const saved = r.against;
            if (!saved) break;
            const choice = await new Promise<Choice>((resolve) => {
              decide.current = resolve;
              setClash({ fresh, saved });
            });
            setClash(undefined);
            if (choice === "saved") break;
            if (choice === "new") replaced.push(saved);
            settled.push({ factId: saved.id, how: choice === "new" ? "replace" : "both" });
          }
        }
      } finally {
        setDone(kept); // also when a later one failed, so what was saved can be undone
        await refresh();
      }
      return kept;
    },
  });
  const undo = useMutation({
    mutationFn: async () => {
      for (const d of done) {
        await read(agents.DELETE("/v1/facts/{factId}", { params: { path: { factId: d.id } } }));
        for (const old of d.replaced) {
          const again = { id: crypto.randomUUID(), text: old.text, passageIds: old.sources.map((s) => s.passageId) };
          const settled: Settled = [];
          for (let r = await post(matterId, again, settled); r.against; r = await post(matterId, again, settled))
            settled.push({ factId: r.against.id, how: "both" }); // it stood beside them before
        }
      }
    },
    onSuccess: () => setDone([]),
    onSettled: refresh,
  });
  return {
    save: save.mutateAsync,
    undo: undo.mutate,
    done,
    clash,
    choose: (c: Choice) => decide.current?.(c),
    busy: save.isPending || undo.isPending,
    error: save.error ?? undo.error,
  };
}

/** What happened to the facts just saved: a clash to settle, or a line with Undo. */
export function Saving({ of: s }: { of: ReturnType<typeof useSaving> }) {
  return (
    <>
      {s.error && <ErrorNote error={s.error} />}
      {s.clash && (
        <div role="alert" className="my-3 rounded border border-line bg-side p-3 text-[13px]">
          <p className="m-0 font-medium">This disagrees with a saved fact. Which is right?</p>
          <dl className="m-0 mt-2 grid gap-2 sm:grid-cols-2">
            <div className="rounded border border-line bg-page p-2">
              <dt className="text-soft">New</dt>
              <dd className="m-0 wrap-anywhere">{s.clash.fresh.text}</dd>
            </div>
            <div className="rounded border border-line bg-page p-2">
              <dt className="text-soft">Saved on {day(s.clash.saved.changedAt)}</dt>
              <dd className="m-0 wrap-anywhere">{s.clash.saved.text}</dd>
            </div>
          </dl>
          <div className="mt-3 flex flex-wrap gap-2">
            <Button onClick={() => s.choose("new")}>Use the new one</Button>
            <Button quiet onClick={() => s.choose("saved")}>
              Keep the saved one
            </Button>
            <Button quiet onClick={() => s.choose("both")}>
              Both are right
            </Button>
          </div>
        </div>
      )}
      {s.done.length > 0 && !s.busy && (
        <p role="status" className="my-2 flex flex-wrap items-center gap-2 text-[13px]">
          <span className="text-ok">{count(s.done.length, "fact")} saved to the case facts.</span>
          {s.done.some((d) => d.unchecked) && (
            <span className="text-warn">We could not check them all against the other facts.</span>
          )}
          <Button quiet onClick={() => s.undo()}>
            Undo
          </Button>
        </p>
      )}
    </>
  );
}

export const useFacts = (matterId: string, threadId?: string) =>
  useQuery<FactList>({
    queryKey: ["facts", matterId, threadId ?? ""],
    queryFn: () =>
      read(agents.GET("/v1/matters/{matterId}/facts", { params: { path: { matterId }, query: { threadId } } })),
  });

/** The file and page a fact came from. Without one it is a lawyer's word, which no answer may cite. */
function From({ of: f, onSource }: { of: Pick<Fact, "sources">; onSource?: (s: Source) => void }) {
  if (f.sources.length === 0) return <span>In your own words, so never cited</span>;
  return f.sources.map((s, i) => (
    <span key={s.passageId}>
      {i > 0 && "; "}
      {onSource ? (
        <button
          type="button"
          className="cursor-pointer border-0 bg-transparent p-0 text-inherit underline decoration-line underline-offset-2 hover:text-ink"
          onClick={() => onSource({ ...s, kind: "file", citations: [], decided: "", paragraph: 0 })}
        >
          {s.title}, page {s.page}
        </button>
      ) : (
        `${s.title}, page ${s.page}`
      )}
    </span>
  ));
}

/** The facts the lawyers settled. Every answer in the matter builds on them. */
export function SavedFacts({ matter, onSource }: { matter: Matter; onSource: (s: Source) => void }) {
  const edit = canEdit(matter);
  const facts = useFacts(matter.id);
  const [words, setWords] = useState("");
  const saving = useSaving(matter.id);
  const saved = facts.data?.facts.filter((f) => f.state === "saved") ?? [],
    proposed = facts.data?.facts.filter((f) => f.state === "proposed") ?? [];
  const full = !!facts.data && saved.length >= facts.data.most;
  return (
    <section>
      <Eyebrow as="h2">Saved facts</Eyebrow>
      <p className="m-0 mt-1 text-[13px] text-soft">
        Every answer in this matter takes these as settled and cites the pages behind them. Everyone on the matter sees
        them.
      </p>
      {facts.isPending && <Waiting>Loading the facts…</Waiting>}
      {facts.error && <ErrorNote error={facts.error} retry={() => void facts.refetch()} />}
      {proposed.length > 0 && (
        <div className="mt-3">
          <p className="m-0 text-[13px] font-medium">Proposed by the agent. Not used until someone saves them.</p>
          <ul className="m-0 mt-1 list-none p-0">
            {proposed.map((f) => (
              <Line key={f.id} fact={f} matter={matter} onSource={onSource} />
            ))}
          </ul>
        </div>
      )}
      {facts.isSuccess && saved.length === 0 && <p className="text-soft">No facts are saved yet.</p>}
      <ul className="m-0 mt-2 list-none p-0">
        {saved.map((f) => (
          <Line key={f.id} fact={f} matter={matter} onSource={onSource} />
        ))}
      </ul>
      <Saving of={saving} />
      {edit &&
        facts.isSuccess &&
        (full ? (
          <p className="text-[13px] text-warn">
            This matter keeps {saved.length} facts, which is the most it can. Delete one to add another.
          </p>
        ) : (
          <form
            className="mt-3 flex items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void saving.save([{ id: crypto.randomUUID(), text: words.trim() }]).then(
                () => setWords(""),
                () => undefined, // shown above; the words are kept
              );
            }}
          >
            <label className="block flex-1 text-[13px] text-soft">
              Add a fact in your own words
              <input
                value={words}
                maxLength={500}
                onChange={(e) => setWords(e.target.value)}
                placeholder="For example: We act for the buyer"
                className="mt-1 block w-full rounded border border-line bg-page px-3 py-2 text-sm text-ink"
              />
            </label>
            <Button type="submit" disabled={!words.trim() || saving.busy}>
              {saving.busy ? "Checking…" : "Add fact"}
            </Button>
          </form>
        ))}
    </section>
  );
}

function Line({ fact: f, matter, onSource }: { fact: Fact; matter: Matter; onSource: (s: Source) => void }) {
  const cache = useQueryClient();
  const [words, setWords] = useState<string>();
  const saving = useSaving(matter.id);
  const remove = useMutation({
    mutationFn: () => read(agents.DELETE("/v1/facts/{factId}", { params: { path: { factId: f.id } } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["facts", matter.id] }),
  });
  const save = (text: string) =>
    void saving.save([{ id: f.id, text, existing: true }]).then(
      () => setWords(undefined),
      () => undefined,
    );
  const busy = saving.busy || remove.isPending,
    proposed = f.state === "proposed";
  return (
    <li className="border-t border-line py-2.5">
      {words !== undefined ? (
        <form
          className="flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            save(words.trim());
          }}
        >
          <input
            aria-label="Fact"
            autoFocus
            maxLength={500}
            value={words}
            onChange={(e) => setWords(e.target.value)}
            className="min-w-[200px] flex-1 rounded border border-line bg-page px-3 py-1.5 text-sm text-ink"
          />
          <Button type="submit" disabled={!words.trim() || busy}>
            Save
          </Button>
          <Button quiet disabled={busy} onClick={() => setWords(undefined)}>
            Cancel
          </Button>
        </form>
      ) : (
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <p className="m-0 wrap-anywhere">{f.text}</p>
            <p className="m-0 text-xs text-soft">
              <From of={f} onSource={onSource} />
              {!proposed && ` · saved by ${f.mine ? "you" : "a colleague"} on ${day(f.changedAt)}`}
            </p>
          </div>
          {canEdit(matter) && (
            <div className="flex gap-2">
              {proposed && (
                <Button disabled={busy} onClick={() => save(f.text)}>
                  Save
                </Button>
              )}
              <Button quiet disabled={busy} onClick={() => setWords(f.text)}>
                Edit
              </Button>
              <Button quiet disabled={busy} onClick={() => remove.mutate()}>
                {proposed ? "Dismiss" : "Delete"}
              </Button>
            </div>
          )}
        </div>
      )}
      {/* An edit has no undo: the old words are gone. So only a clash or a failure shows. */}
      <Saving of={{ ...saving, done: [] }} />
      {remove.error && <ErrorNote error={remove.error} />}
    </li>
  );
}

/** The points of an answer that can stand as facts: what the matter's files say, with nothing in doubt. */
export const candidates = (q: Question) =>
  q.paragraphs.filter(
    (p) =>
      !p.warning &&
      !p.calculation &&
      !p.table &&
      p.text.length <= 500 &&
      p.sources.length > 0 &&
      p.sources.length <= 8 &&
      p.sources.every((s) => s.kind === "file" && s.passageId),
  );

/** Offers what an answer found as case facts. Nothing is saved until the lawyer ticks and saves it. */
export function FactsFromAnswer({ matter, question }: { matter: Matter; question: Question }) {
  const facts = useFacts(matter.id);
  const saving = useSaving(matter.id);
  const [open, setOpen] = useState(false);
  const [off, setOff] = useState<number[]>([]);
  const [words, setWords] = useState<Record<number, string>>({});
  const known = new Set(facts.data?.facts.map((f) => f.text));
  const all = facts.data ? candidates(question).filter((p) => !known.has(p.text)) : [];
  const chosen = all.filter((p) => !off.includes(p.number) && (words[p.number] ?? p.text).trim());
  const list = open && all.length > 0;
  if (all.length === 0 && saving.done.length === 0 && !saving.clash && !saving.error) return null;
  return (
    <div className="mt-3 text-[13px]">
      {!list && all.length > 0 && !saving.busy && (
        <p className="m-0 flex items-center gap-2 text-soft">
          {count(all.length, "point")} could be saved as {all.length === 1 ? "a case fact" : "case facts"}.
          <Button quiet onClick={() => setOpen(true)}>
            See {all.length === 1 ? "it" : "them"}
          </Button>
        </p>
      )}
      {list && !saving.busy && (
        <form
          className="rounded border border-line p-3"
          onSubmit={(e) => {
            e.preventDefault();
            void saving
              .save(
                chosen.map((p) => ({
                  id: crypto.randomUUID(),
                  text: (words[p.number] ?? p.text).trim(),
                  passageIds: p.sources.map((s) => s.passageId),
                })),
              )
              .then(
                () => setOpen(false),
                () => undefined,
              );
          }}
        >
          <p className="m-0 mb-2 text-soft">Later answers in this matter take a saved fact as settled.</p>
          {all.map((p, i) => (
            <div key={p.number} className="flex items-start gap-2 border-t border-line py-2">
              <input
                type="checkbox"
                aria-label={`Save point ${i + 1}`}
                className="mt-2"
                checked={!off.includes(p.number)}
                onChange={(e) => setOff((o) => (e.target.checked ? o.filter((n) => n !== p.number) : [...o, p.number]))}
              />
              <div className="min-w-0 flex-1">
                <textarea
                  aria-label={`Words of point ${i + 1}`}
                  rows={2}
                  maxLength={500}
                  value={words[p.number] ?? p.text}
                  onChange={(e) => setWords((w) => ({ ...w, [p.number]: e.target.value }))}
                  className="block w-full resize-y rounded border border-line bg-page px-2 py-1.5 text-sm text-ink"
                />
                <span className="text-xs text-soft">
                  <From of={p} />
                </span>
              </div>
            </div>
          ))}
          <div className="mt-2 flex gap-2">
            <Button type="submit" disabled={chosen.length === 0}>
              Save {count(chosen.length, "fact")}
            </Button>
            <Button quiet onClick={() => setOpen(false)}>
              Not now
            </Button>
          </div>
        </form>
      )}
      {saving.busy && !saving.clash && <Waiting>Checking against the saved facts…</Waiting>}
      <Saving of={saving} />
    </div>
  );
}

/** "Remember that the notice was sent on 3 March" gives the fact; a question gives nothing. */
export function remembered(text: string) {
  const said = /^\s*(?:please\s+)?remember\b\s*(?:that\b\s*|:\s*)?(\S[\s\S]*)$/i.exec(text)?.[1]?.trim();
  if (!said || said.endsWith("?") || said.length > 500) return undefined;
  return said.charAt(0).toUpperCase() + said.slice(1);
}

/** Which case facts this thread uses. A tick taken away counts for this person and this thread only. */
export function ThreadFacts({ matterId, threadId, named }: { matterId: string; threadId: string; named?: boolean }) {
  const cache = useQueryClient();
  const facts = useFacts(matterId, threadId);
  const tick = useMutation({
    mutationFn: ({ id, use }: { id: string; use: boolean }) => {
      const params = { path: { factId: id, threadId } };
      return use
        ? read(agents.DELETE("/v1/facts/{factId}/threads/{threadId}", { params }))
        : read(agents.PUT("/v1/facts/{factId}/threads/{threadId}", { params }));
    },
    onSettled: () => cache.invalidateQueries({ queryKey: ["facts", matterId, threadId] }),
  });
  const saved = facts.data?.facts.filter((f) => f.state === "saved") ?? [];
  if (facts.error) return <ErrorNote error={facts.error} retry={() => void facts.refetch()} />;
  if (saved.length === 0) return null;
  const used = saved.filter((f) => !f.leftOut).length;
  return (
    <details className="mb-3 text-[13px]">
      <summary className="cursor-pointer text-soft hover:text-ink">
        Case facts used here
        {named && (
          <>
            {" "}
            from <MatterName id={matterId} />
          </>
        )}
        : {used === saved.length ? used : `${used} of ${saved.length}`}
      </summary>
      <p className="m-0 mt-2 text-soft">Untick one to leave it out of this thread. Only your answers here change.</p>
      {tick.error && <ErrorNote error={tick.error} />}
      <ul className="m-0 mt-1 list-none p-0">
        {saved.map((f) => (
          <li key={f.id}>
            <label className="flex cursor-pointer items-start gap-2 py-1">
              <input
                type="checkbox"
                className="mt-1"
                checked={!f.leftOut}
                disabled={tick.isPending}
                onChange={(e) => tick.mutate({ id: f.id, use: e.target.checked })}
              />
              <span className="wrap-anywhere">{f.text}</span>
            </label>
          </li>
        ))}
      </ul>
    </details>
  );
}

/** Each answered request of a thread with the first point of its conclusion, or its first point. */
export function soFar(turns: { q?: Question; task?: Task }[]) {
  return turns.flatMap(({ q, task }) => {
    if (q?.status === "answered") {
      const point = q.paragraphs.find((p) => p.section === "conclusion") ?? q.paragraphs[0];
      return point ? [{ id: q.id, asked: q.text, point: point.text }] : [];
    }
    const point = task?.status === "answered" ? view(task.events).paragraphs[0] : undefined;
    return task && point ? [{ id: task.id, asked: task.text, point: point.text }] : [];
  });
}

/** The thread in short. Our code picks the points, so it says only what was checked. */
export function SoFar({ turns }: { turns: { q?: Question; task?: Task }[] }) {
  const all = soFar(turns);
  if (all.length < 2) return null; // one answer is its own summary
  return (
    <details className="mb-3 text-[13px]">
      <summary className="cursor-pointer text-soft hover:text-ink">This thread so far</summary>
      <dl className="m-0 mt-2 grid gap-2">
        {all.map((t) => (
          <div key={t.id}>
            <dt className="text-soft">{t.asked}</dt>
            <dd className="m-0 wrap-anywhere">{t.point}</dd>
          </div>
        ))}
      </dl>
    </details>
  );
}
