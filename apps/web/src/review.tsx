import { agents, core, type Matter, type Problem, type ProblemList, read, type Source } from "@legalai/api-client";
import type { ReadingList, UnsureReading } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { canEdit } from "./data";
import { differing, figuresDiffering } from "./differ";
import { SourcePanel } from "./thread";
import { Button, ErrorNote, Eyebrow, Label, Waiting } from "./ui";

export const readingsQuery = (matterId: string) => ({
  queryKey: ["readings", matterId],
  queryFn: (): Promise<ReadingList> =>
    read(
      core.GET("/v1/matters/{matterId}/readings", {
        params: { path: { matterId } },
      }),
    ),
});

type Settled = { settled: "open" | "one" | "both"; source?: number };

/** What needs a lawyer's eye: papers that disagree, and figures that were hard to read. */
export function Review({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const problems = useQuery<ProblemList>({
    queryKey: ["problems", matter.id],
    queryFn: () =>
      read(
        agents.GET("/v1/matters/{matterId}/problems", {
          params: { path: { matterId: matter.id } },
        }),
      ),
  });
  const readings = useQuery(readingsQuery(matter.id));
  const settle = useMutation({
    mutationFn: ({ id, ...body }: Settled & { id: string }) =>
      read(
        agents.PUT("/v1/problems/{itemId}/settle", {
          params: { path: { itemId: id } },
          body,
        }),
      ),
    onSuccess: () =>
      Promise.all([
        cache.invalidateQueries({ queryKey: ["problems", matter.id] }),
        cache.invalidateQueries({ queryKey: ["brief", matter.id] }),
      ]),
  });
  const edit = canEdit(matter) && matter.status === "active";
  const disagree = (problems.data?.problems ?? []).filter((p) => p.kind === "contradiction");
  const open = disagree.filter((p) => p.review === "open"),
    settled = disagree.filter((p) => p.review !== "open");
  const unsure = readings.data?.readings ?? [];
  const hard = unsure.filter((r) => r.decision === "open"),
    decided = unsure.filter((r) => r.decision !== "open");
  const show = (p: Problem, i: number) => {
    const s = p.sources[i];
    if (s)
      setSource({
        kind: "file",
        passageId: s.passageId,
        title: s.title,
        citations: [],
        decided: "",
        paragraph: 0,
        page: s.page,
      });
  };
  const card = (p: Problem) => (
    <Disagreement
      key={p.id}
      p={p}
      edit={edit}
      busy={settle.isPending}
      onOpen={(i) => show(p, i)}
      onSettle={(to) => settle.mutate({ id: p.id, ...to })}
    />
  );
  return (
    <div className="grid gap-9">
      <section aria-label="Papers that disagree">
        <Eyebrow as="h2">Papers that disagree{open.length > 0 && ` · ${open.length}`}</Eyebrow>
        {problems.isPending && <Waiting>Loading…</Waiting>}
        {problems.error && <ErrorNote error={problems.error} retry={() => void problems.refetch()} />}
        {settle.error && <ErrorNote error={settle.error} />}
        {problems.isSuccess && open.length === 0 && (
          <p className="m-0 mt-2 text-soft">
            {disagree.length > 0
              ? "Every one is settled."
              : problems.data.run
                ? "None was found. That does not show that the papers agree."
                : "Nobody has compared the papers yet. Look for problems under Findings, or let legalAI go over the matter."}
          </p>
        )}
        <ul className="m-0 mt-2 grid list-none gap-4 p-0">{open.map(card)}</ul>
      </section>
      <section aria-label="Hard to read">
        <Eyebrow as="h2">Hard to read{!!readings.data?.open && ` · ${readings.data.open}`}</Eyebrow>
        <p className="m-0 mt-1 text-[13px] text-soft">
          Lines of scanned pages whose figures came out differently when they were read a second time, or look mistyped.
          Look at the page, then say what it says.
        </p>
        {readings.isPending && <Waiting>Loading…</Waiting>}
        {readings.error && <ErrorNote error={readings.error} retry={() => void readings.refetch()} />}
        {readings.isSuccess && hard.length === 0 && <p className="m-0 mt-2 text-soft">No line waits for you.</p>}
        <ul className="m-0 mt-2 list-none border-b border-line p-0 empty:border-0">
          {hard.map((r) => (
            <Reading key={r.id} r={r} matterId={matter.id} edit={edit} />
          ))}
        </ul>
        {!!readings.data && readings.data.open > hard.length && (
          <p className="m-0 mt-2 text-[13px] text-soft">
            The first {hard.length} are shown. The rest follow as you decide these.
          </p>
        )}
      </section>
      {(settled.length > 0 || decided.length > 0) && (
        <section aria-label="Settled">
          <Eyebrow as="h2">Settled</Eyebrow>
          <ul className="m-0 mt-2 grid list-none gap-4 p-0">{settled.map(card)}</ul>
          {decided.length > 0 && (
            <ul className="m-0 mt-4 list-none border-b border-line p-0">
              {decided.map((r) => (
                <Reading key={r.id} r={r} matterId={matter.id} edit={edit} />
              ))}
            </ul>
          )}
        </section>
      )}
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

/** How a settled one was settled, in words. */
export function howSettled(p: Problem): string {
  if (p.settled === "both") return "Both are right";
  if (p.settled === "one") return `${p.sources[p.rightSource ?? 0]?.title ?? "One of them"} is right`;
  return p.review === "accepted" ? "Accepted under Findings" : "Dismissed under Findings";
}

function Disagreement({
  p,
  edit,
  busy,
  onOpen,
  onSettle,
}: {
  p: Problem;
  edit: boolean;
  busy: boolean;
  onOpen: (source: number) => void;
  onSettle: (to: Settled) => void;
}) {
  const open = p.review === "open";
  return (
    <li className="rounded border border-line px-4 py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <h3 className="m-0 text-sm font-semibold">{p.title}</h3>
        {!open && (
          <span className="flex items-center gap-2">
            <Label look={p.review === "dismissed" ? "plain" : "ok"}>{howSettled(p)}</Label>
            {edit && (
              <Button quiet disabled={busy} onClick={() => onSettle({ settled: "open" })}>
                Undo
              </Button>
            )}
          </span>
        )}
      </div>
      <div className="mt-3 grid gap-3 sm:grid-cols-2">
        {p.sources.map((s, i) => {
          const other = p.sources[i === 0 ? 1 : 0];
          const right = p.settled === "one" && p.rightSource === i;
          return (
            <div
              key={i}
              className={`flex flex-col gap-2 rounded border px-3 py-2.5 ${right ? "border-ink" : "border-line"}`}
            >
              <button
                type="button"
                onClick={() => onOpen(i)}
                className="cursor-pointer self-start border-0 bg-transparent p-0 text-left text-[13px] text-soft underline decoration-line underline-offset-2 hover:text-ink"
              >
                {s.title}, page {s.page}
              </button>
              <p className="m-0 flex-1 wrap-anywhere">
                “
                {(other ? differing(s.quote, other.quote) : [{ text: s.quote, differs: false }]).map((w, n) =>
                  w.differs ? (
                    <mark key={n} className="bg-wait/35 text-ink">
                      {w.text}
                    </mark>
                  ) : (
                    w.text
                  ),
                )}
                ”
              </p>
              {open && edit && (
                <span>
                  <Button quiet disabled={busy} onClick={() => onSettle({ settled: "one", source: i })}>
                    This one is right
                    <span className="sr-only">: {s.title}</span>
                  </Button>
                </span>
              )}
            </div>
          );
        })}
      </div>
      {open && edit && (
        <p className="m-0 mt-3">
          <Button quiet disabled={busy} onClick={() => onSettle({ settled: "both" })}>
            Both are right
          </Button>
        </p>
      )}
    </li>
  );
}

function Reading({ r, matterId, edit }: { r: UnsureReading; matterId: string; edit: boolean }) {
  const cache = useQueryClient();
  const [text, setText] = useState<string>();
  const decide = useMutation({
    mutationFn: (body: { decision: UnsureReading["decision"]; corrected?: string }) =>
      read(
        core.PUT("/v1/matters/{matterId}/readings/{readingId}", {
          params: { path: { matterId, readingId: r.id } },
          body,
        }),
      ),
    onSuccess: async () => {
      setText(undefined);
      await Promise.all(["readings", "files"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] })));
      // The words of any passage may be other ones now.
      await cache.invalidateQueries({ queryKey: ["place", matterId] });
    },
  });
  const correct = (e: FormEvent) => {
    e.preventDefault();
    if (text?.trim()) decide.mutate({ decision: "corrected", corrected: text.trim() });
  };
  const line = (what: string, words: string, against: string) => (
    <p className="m-0 flex gap-3">
      <span className="w-24 shrink-0 text-[13px] text-soft">{what}</span>
      <span className="min-w-0 wrap-anywhere">
        {words
          ? (r.decision === "corrected" ? differing : figuresDiffering)(words, against).map((w, n) =>
              w.differs ? (
                <mark key={n} className="bg-wait/35 text-ink">
                  {w.text}
                </mark>
              ) : (
                w.text
              ),
            )
          : "Nothing"}
      </span>
    </p>
  );
  return (
    <li className="border-t border-line py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid min-w-0 flex-1 gap-1">
          <Link
            to="/matters/$matterId/file"
            params={{ matterId }}
            search={{ file: r.fileId, page: r.page }}
            className="text-[13px] text-soft"
          >
            {r.fileName}, page {r.page}
          </Link>
          {line("Read as", r.readAs, r.decision === "corrected" ? r.corrected : r.second)}
          {r.decision === "corrected" ? (
            line("Corrected to", r.corrected, r.readAs)
          ) : r.second !== r.readAs ? (
            line("Second time", r.second, r.readAs)
          ) : (
            <p className="m-0 text-[13px] text-soft">It read the same twice, but a figure here has an unusual form.</p>
          )}
        </div>
        {r.decision !== "open" ? (
          <span className="flex items-center gap-2">
            <Label look="ok">{r.decision === "right" ? "Read right" : "Corrected"}</Label>
            {edit && (
              <Button quiet disabled={decide.isPending} onClick={() => decide.mutate({ decision: "open" })}>
                Undo
              </Button>
            )}
          </span>
        ) : (
          edit &&
          text === undefined && (
            <span className="flex gap-2">
              <Button quiet disabled={decide.isPending} onClick={() => decide.mutate({ decision: "right" })}>
                That's right
              </Button>
              <Button quiet onClick={() => setText(r.readAs)}>
                Correct it
              </Button>
            </span>
          )
        )}
      </div>
      {text !== undefined && r.decision === "open" && (
        <form onSubmit={correct} className="mt-2 flex flex-wrap items-end gap-2">
          <label className="grid min-w-0 flex-1 gap-1 text-[13px]">
            <span className="text-soft">The whole line, as the page has it</span>
            <input
              autoFocus
              value={text}
              maxLength={500}
              onChange={(e) => setText(e.target.value)}
              className="w-full rounded border border-line bg-page px-2 py-1 text-ink"
            />
          </label>
          <Button type="submit" disabled={decide.isPending || !text.trim()}>
            Save
          </Button>
          <Button quiet onClick={() => setText(undefined)}>
            Cancel
          </Button>
        </form>
      )}
      {decide.error && <ErrorNote error={decide.error} />}
      {r.decision === "corrected" && !r.used && (
        <p className="m-0 mt-1 text-[13px] text-warn">
          Saved here only. This line is not on the page exactly once, so search and answers still use the first reading.
        </p>
      )}
    </li>
  );
}
