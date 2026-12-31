import {
  agents,
  type DateList,
  type DateCheck,
  type FoundDate,
  type Matter,
  read,
  type Review,
  type ChronologyRun,
  type ChronologyRunDetail,
  type Source,
  type TimeLimit,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { ExportButtons } from "./export";
import { day } from "./format";
import { Warning } from "./answer";
import { SourcePanel } from "./thread";
import { gone } from "./data";
import { ArrowUpDown, Button, Eyebrow, Flag, Label, ErrorNote, Search, Waiting } from "./ui";

const active = (r?: ChronologyRun) => r !== undefined && ["planning", "waiting", "working"].includes(r.status);
const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

/** A day as the document gives it. A missing year is said, never guessed. */
export const when = (d: FoundDate) =>
  d.noYear
    ? `${new Date(`${d.day}T00:00:00`).toLocaleDateString("en-IN", { day: "numeric", month: "long" })}, year not stated`
    : day(`${d.day}T00:00:00`);

type Placed = Pick<FoundDate, "passageId" | "fileName" | "page">;
const asSource = (d: Placed): Source => ({
  kind: "file",
  passageId: d.passageId,
  title: d.fileName,
  citations: [],
  decided: "",
  paragraph: 0,
  page: d.page,
});

export function SourceLink({ date, onOpen }: { date: Placed; onOpen: (s: Source) => void }) {
  return (
    <button
      type="button"
      onClick={() => onOpen(asSource(date))}
      className="cursor-pointer border-0 bg-transparent p-0 text-left text-[13px] text-ink underline decoration-line underline-offset-2 hover:decoration-ink"
    >
      {date.fileName}, page {date.page}
    </button>
  );
}

function Decide({
  review,
  can,
  confirm = true,
  onChange,
}: {
  review: Review;
  can: boolean;
  confirm?: boolean;
  onChange: (r: Review) => void;
}) {
  if (review !== "open")
    return (
      <span className="flex items-center gap-2">
        <Label look={review === "confirmed" ? "ok" : "plain"}>
          {review === "confirmed" ? "Confirmed" : "Dismissed"}
        </Label>
        {can && (
          <Button quiet onClick={() => onChange("open")}>
            Undo
          </Button>
        )}
      </span>
    );
  return can ? (
    <span className="flex gap-2">
      {confirm && (
        <Button quiet onClick={() => onChange("confirmed")}>
          Confirm
        </Button>
      )}
      <Button quiet onClick={() => onChange("dismissed")}>
        Dismiss
      </Button>
    </span>
  ) : (
    <Label>Not reviewed</Label>
  );
}

/** A date the file does not contain is always called worked out. */
export const ending = (l: TimeLimit) =>
  l.ends ? `Ends ${day(`${l.ends}T00:00:00`)}` : l.canCount ? "Starting date needed" : "Work out yourself";
/** There is nothing to confirm while an end date can still be worked out. */
const canConfirm = (l: TimeLimit) => l.ends !== undefined || !l.canCount;

/** How a limit was counted, and the place to give the day it runs from. */
function Counting({ limit, can }: { limit: TimeLimit; can: boolean }) {
  const cache = useQueryClient();
  const [typing, setTyping] = useState(false);
  const [start, setStart] = useState("");
  const save = useMutation({
    mutationFn: () =>
      read(
        agents.PUT("/v1/time-limits/{itemId}/start", { params: { path: { itemId: limit.id } }, body: { day: start } }),
      ),
    onSuccess: () => {
      setTyping(false);
      setStart("");
      return Promise.all([
        cache.invalidateQueries({ queryKey: ["dates"] }),
        cache.invalidateQueries({ queryKey: ["findings"] }),
      ]);
    },
  });
  const asks = can && limit.canCount && limit.review !== "dismissed";
  return (
    <div className="my-1 text-[13px] text-soft">
      {limit.ends ? (
        <p className="m-0">
          Worked out by us: {limit.note}{" "}
          {limit.startFrom === "file" ? (
            <>The starting date is written in the file as “{limit.startWritten}”.</>
          ) : (
            "A lawyer gave the starting date."
          )}
        </p>
      ) : (
        <p className="m-0">
          {limit.canCount
            ? "The file does not say for certain when this begins, so there is no end date yet."
            : limit.note}
        </p>
      )}
      {asks && limit.ends && !typing && (
        <button
          type="button"
          onClick={() => setTyping(true)}
          className="mt-1 cursor-pointer border-0 bg-transparent p-0 text-ink underline decoration-line underline-offset-2 hover:decoration-ink"
        >
          Change the starting date
        </button>
      )}
      {asks && (typing || !limit.ends) && (
        <form
          className="mt-2 flex flex-wrap items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <label className="flex items-center gap-2">
            Starting date
            <input
              type="date"
              required
              min="1800-01-01"
              max="2200-12-31"
              value={start}
              onChange={(e) => setStart(e.target.value)}
              className="rounded border border-line bg-page px-2 py-1 text-ink"
            />
          </label>
          <Button quiet type="submit" disabled={!start || save.isPending}>
            Work out the end date
          </Button>
          {typing && (
            <Button quiet onClick={() => setTyping(false)}>
              Cancel
            </Button>
          )}
        </form>
      )}
      {save.error && <ErrorNote error={save.error} />}
    </div>
  );
}

const partWords: Record<ChronologyRunDetail["parts"][number]["status"], string> = {
  waiting: "Waiting",
  reading: "Reading",
  sorting: "Sorting dates",
  done: "Done",
  partial: "Check this",
  failed: "Could not be read",
  stopped: "Stopped",
};

export function RunCard({ run, canEdit }: { run: ChronologyRun; canEdit: boolean }) {
  const cache = useQueryClient();
  const params = { path: { runId: run.id } };
  const detail = useQuery<ChronologyRunDetail>({
    queryKey: ["run", run.id, run.status],
    queryFn: () => read(agents.GET("/v1/chronology-runs/{runId}", { params })),
    refetchInterval: (q) => (!gone(q.state.error) && active(run) ? 1500 : false),
  });
  const settle = () =>
    Promise.all([
      cache.invalidateQueries({ queryKey: ["runs", run.matterId] }),
      cache.invalidateQueries({ queryKey: ["waiting"] }),
    ]);
  const approve = useMutation({
    mutationFn: () => read(agents.POST("/v1/chronology-runs/{runId}/approve", { params })),
    onSuccess: settle,
  });
  const stop = useMutation({
    mutationFn: () => read(agents.POST("/v1/chronology-runs/{runId}/stop", { params })),
    onSuccess: settle,
  });
  const parts = detail.data?.parts ?? [];
  const done = detail.data?.run.filesDone ?? run.filesDone;
  const title =
    run.status === "waiting"
      ? `Read ${count(run.files, "file")}, ${count(run.pages, "page")}?`
      : run.status === "planning"
        ? "Planning the task…"
        : run.status === "working"
          ? `Reading files: ${done} of ${run.files} done`
          : run.status === "failed"
            ? run.problem
            : run.status === "stopped"
              ? `Stopped after ${done} of ${run.files} files`
              : `Read ${count(run.files, "file")}`;
  return (
    <section aria-label="Chronology task" className="my-4 rounded border border-line p-4">
      <div className="flex items-start justify-between gap-4">
        <p role="status" className="m-0 font-medium">
          {title}
        </p>
        {canEdit && active(run) && (
          <div className="flex gap-2">
            {run.status === "waiting" && (
              <Button disabled={approve.isPending || approve.isSuccess} onClick={() => approve.mutate()}>
                Start reading
              </Button>
            )}
            <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>
              {run.status === "waiting" ? "Cancel" : "Stop"}
            </Button>
          </div>
        )}
      </div>
      {run.status === "waiting" && (
        <p className="m-0 mt-1 text-sm text-soft">
          Each date found will be listed with the sentence it comes from. Nothing starts until you agree.
        </p>
      )}
      {run.status === "stopped" && (
        <p className="m-0 mt-1 text-sm text-soft">{run.problem || "The dates found before that are kept."}</p>
      )}
      {(approve.error ?? stop.error) && <ErrorNote error={approve.error ?? stop.error} />}
      {parts.length > 0 && (
        <details className="mt-3 text-sm" open={active(run)}>
          <summary className="cursor-pointer text-soft">What it reads</summary>
          <ul className="m-0 mt-2 list-none p-0">
            {parts.map((p) => (
              <li key={p.id} className="flex justify-between gap-4 border-t border-line py-1.5">
                <span className="min-w-0 truncate">
                  {p.fileName} <span className="text-soft">{count(p.pages, "page")}</span>
                </span>
                <span className="shrink-0 text-right">
                  {p.status === "partial" || p.status === "failed" ? (
                    <Label look="warn">{partWords[p.status]}</Label>
                  ) : (
                    <span className="text-soft">{partWords[p.status]}</span>
                  )}
                  {p.status !== "waiting" && p.status !== "reading" && p.status !== "failed" && (
                    <span className="ml-2">
                      {count(p.dates, "date")}
                      {p.timeLimits > 0 && `, ${count(p.timeLimits, "time limit")}`}
                    </span>
                  )}
                  {p.note && <span className="block text-soft">{p.note}</span>}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}

const kindWords: Record<FoundDate["kind"], string> = {
  event: "",
  deadline: "Possible deadline",
  reference: "Reference",
  unsorted: "Not sorted",
};

export function Dates({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const [references, setReferences] = useState(false);
  const canEdit = matter.role !== "viewer" && matter.status === "active";
  const path = { matterId: matter.id };
  const runs = useQuery<ChronologyRun[]>({
    queryKey: ["runs", matter.id],
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/chronology-runs", { params: { path } }))).chronologyRuns,
    refetchInterval: (q) => (!gone(q.state.error) && active(q.state.data?.[0]) ? 1500 : false),
  });
  const last = runs.data?.[0];
  // A new status or a finished document means new dates to show.
  const dates = useQuery<DateList>({
    queryKey: ["dates", matter.id, last?.status, last?.filesDone],
    placeholderData: (old) => old,
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/dates", { params: { path } })),
  });
  const start = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/chronology-runs", {
          params: { path },
          body: { id: crypto.randomUUID(), recipe: "chronology" },
        }),
      ),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["runs", matter.id] }),
  });
  const review = useMutation({
    mutationFn: ({ id, to }: { id: string; to: Review }) =>
      read(agents.PUT("/v1/dates/{itemId}/review", { params: { path: { itemId: id } }, body: { review: to } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["dates", matter.id] }),
  });
  // The end date goes back with a confirmation, so a lawyer confirms only what they saw.
  const reviewTimeLimit = useMutation({
    mutationFn: ({ limit, to }: { limit: TimeLimit; to: Review }) =>
      read(
        agents.PUT("/v1/time-limits/{itemId}/review", {
          params: { path: { itemId: limit.id } },
          body: { review: to, ends: limit.ends },
        }),
      ),
    onSettled: () => cache.invalidateQueries({ queryKey: ["dates", matter.id] }),
  });
  const found = dates.data?.dates ?? [];
  const limits = dates.data?.timeLimits ?? [];
  const main = found.filter((d) => d.kind !== "reference");
  const other = found.filter((d) => d.kind === "reference");
  const row = (d: FoundDate) => (
    <li
      key={d.id}
      className={`grid grid-cols-[150px_1fr_auto] items-start gap-4 max-md:grid-cols-1 max-md:gap-2 border-t border-line py-3 ${d.review === "dismissed" ? "opacity-60" : ""}`}
    >
      <span className="font-medium">
        {when(d)}
        {kindWords[d.kind] && (
          <span className="mt-1 block">
            <Label look={d.kind === "deadline" ? "warn" : "plain"}>{kindWords[d.kind]}</Label>
          </span>
        )}
      </span>
      <span>
        <span className="block">{d.sentence}</span>
        <Warning text={d.warning} />
        <SourceLink date={d} onOpen={setSource} />
      </span>
      <Decide review={d.review} can={canEdit} onChange={(to) => review.mutate({ id: d.id, to })} />
    </li>
  );
  const limitRow = (l: TimeLimit) => (
    <li
      key={l.id}
      className={`grid grid-cols-[150px_1fr_auto] items-start gap-4 max-md:grid-cols-1 max-md:gap-2 border-t border-dashed border-line py-3 ${l.review === "dismissed" ? "opacity-60" : ""}`}
    >
      <span className="font-medium italic">
        {ending(l)}
        <span className="mt-1 block not-italic">
          <Label look={l.ends ? "open" : "warn"}>{l.ends ? "Worked out, not in the file" : "Time limit"}</Label>
        </span>
      </span>
      <span>
        <span className="block">{l.sentence}</span>
        <Warning text={l.warning} />
        <Counting limit={l} can={canEdit} />
        <SourceLink date={l} onOpen={setSource} />
      </span>
      <Decide
        review={l.review}
        can={canEdit}
        confirm={canConfirm(l)}
        onChange={(to) => reviewTimeLimit.mutate({ limit: l, to })}
      />
    </li>
  );
  // Worked-out dates stand among the others by day. A date without a year comes last.
  const timeline = [
    ...main.map((d) => ({ at: d.noYear ? "9999" : d.day, row: row(d) })),
    ...limits.flatMap((l) => (l.ends ? [{ at: l.ends, row: limitRow(l) }] : [])),
  ].sort((a, b) => a.at.localeCompare(b.at));
  const open = limits.filter((l) => !l.ends);
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9">
        <div className="mx-auto max-w-[960px]">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
            <h2 className="m-0 text-base font-semibold">Dates</h2>
            <span className="ml-auto">
              {!!(dates.data && dates.data.dates.length + dates.data.timeLimits.length) && (
                <ExportButtons path={`/v1/matters/${matter.id}/dates/export`} name={`${matter.name}, chronology`} />
              )}
            </span>
            {canEdit && runs.isSuccess && !active(last) && (
              <Button disabled={start.isPending} onClick={() => start.mutate()}>
                {last ? "Read the files again" : "Build chronology"}
              </Button>
            )}
          </div>
          <p className="m-0 mt-1 text-sm text-soft">
            Dates and time limits in this matter's files, in the file's own words. End dates we worked out are marked.
            Some can be missed, such as dates written in words, so do not rely on this list alone.
          </p>
          {start.error && <ErrorNote error={start.error} />}
          {runs.error && <ErrorNote error={runs.error} retry={() => void runs.refetch()} />}
          {review.error && <ErrorNote error={review.error} />}
          {reviewTimeLimit.error && <ErrorNote error={reviewTimeLimit.error} />}
          {last && <RunCard run={last} canEdit={canEdit} />}
          {dates.isPending && <Waiting>Loading dates…</Waiting>}
          {dates.error && <ErrorNote error={dates.error} retry={() => void dates.refetch()} />}
          {dates.data && found.length + limits.length === 0 && !active(last) && (
            <p className="mt-6 text-soft">
              {last?.status === "finished"
                ? "No dates were found in these files."
                : canEdit
                  ? "Add files first, then build a chronology from them."
                  : "No chronology has been built yet."}
            </p>
          )}
          {open.length > 0 && (
            <section aria-label="Time limits without an end date" className="mt-6">
              <Eyebrow as="h3" className="mb-2">
                Time limits without an end date
              </Eyebrow>
              <ol className="m-0 list-none p-0">{open.map(limitRow)}</ol>
            </section>
          )}
          <ol className="m-0 mt-4 list-none p-0">{timeline.map((t) => t.row)}</ol>
          {other.length > 0 && (
            <section className="mt-6">
              <Button quiet aria-expanded={references} onClick={() => setReferences(!references)}>
                {references ? "Hide" : "Show"} {count(other.length, "date")} that only identify a law, form or judgment
              </Button>
              {references && <ol className="m-0 mt-3 list-none p-0">{other.map(row)}</ol>}
            </section>
          )}
        </div>
      </main>
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

/** Most serious first. "short" is the label in the table; "next" says what to do. */
const findingWords: Record<DateCheck["kind"], { title: string; short: string; next: string; rank: number }> = {
  time_limit: {
    title: "Time limit",
    short: "Check the end date",
    next: "Check the starting date, holidays and court rules, then confirm it.",
    rank: 0,
  },
  possible_deadline: {
    title: "Possible deadline",
    short: "Check who must act",
    next: "Check the date and who must act, then confirm it.",
    rank: 0,
  },
  year_missing: {
    title: "Date without a year",
    short: "Find the year",
    next: "Find out which year is meant before you rely on it.",
    rank: 1,
  },
};
type Order = "serious" | "date";

const textOf = (f: DateCheck) => f.timeLimit ?? f.date;
/** A limit without an end date comes after those that have one. */
const dayOf = (f: DateCheck) => (f.timeLimit ? f.timeLimit.ends : f.date?.day) ?? "9999";
const nextOf = (f: DateCheck) =>
  f.timeLimit && !f.timeLimit.ends && f.timeLimit.canCount
    ? { short: "Give the starting date", next: "Type the day this time limit runs from." }
    : findingWords[f.kind];

/** The findings to show, for what was typed and chosen. */
export function pick(all: DateCheck[], words: string, openOnly: boolean, order: Order): DateCheck[] {
  const w = words.trim().toLowerCase();
  return all
    .filter(
      (f) =>
        (!openOnly || f.review === "open") &&
        (!w || `${findingWords[f.kind].title} ${textOf(f)?.sentence} ${textOf(f)?.fileName}`.toLowerCase().includes(w)),
    )
    .sort(
      (a, b) =>
        (order === "serious" ? findingWords[a.kind].rank - findingWords[b.kind].rank : 0) ||
        dayOf(a).localeCompare(dayOf(b)),
    );
}

export function DateChecks({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [source, setSource] = useState<Source>();
  const [words, setWords] = useState("");
  const [openOnly, setOpenOnly] = useState(false);
  const [order, setOrder] = useState<Order>("serious");
  const canEdit = matter.role !== "viewer" && matter.status === "active";
  const key = ["findings", matter.id];
  const found = useQuery<DateCheck[]>({
    queryKey: key,
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/date-checks", { params: { path: { matterId: matter.id } } })))
        .dateChecks,
  });
  const review = useMutation({
    mutationFn: ({ finding: f, to }: { finding: DateCheck; to: Review }) =>
      read(
        agents.PUT("/v1/date-checks/{itemId}/review", {
          params: { path: { itemId: f.id } },
          body: { review: to, ends: f.timeLimit?.ends },
        }),
      ),
    onSettled: () => cache.invalidateQueries({ queryKey: key }),
  });
  const shown = pick(found.data ?? [], words, openOnly, order);
  const head = (text: string, wide = "") => (
    <th scope="col" className={`border-b border-line px-2 pb-2 text-left align-bottom ${wide}`}>
      <Eyebrow as="p">{text}</Eyebrow>
    </th>
  );
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9">
        <div className="mx-auto max-w-[960px]">
          <h2 className="sr-only">Findings</h2>
          {found.isPending && <Waiting>Loading findings…</Waiting>}
          {found.error && <ErrorNote error={found.error} retry={() => void found.refetch()} />}
          {review.error && <ErrorNote error={review.error} />}
          {found.data?.length === 0 && (
            <p className="text-soft">
              Nothing yet. Build a chronology under Dates to look for deadlines and unclear dates.
            </p>
          )}
          {!!found.data?.length && (
            <>
              <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
                <label className="flex w-full max-w-[310px] items-center gap-2 rounded border border-line px-2.5 py-1.5 text-soft focus-within:border-soft">
                  <Search size={14} aria-hidden />
                  <input
                    type="search"
                    aria-label="Search findings"
                    placeholder="Search findings"
                    value={words}
                    onChange={(e) => setWords(e.target.value)}
                    className="min-w-0 flex-1 bg-transparent text-ink outline-none placeholder:text-soft"
                  />
                </label>
                <div className="flex flex-wrap items-center gap-3 text-[13px]">
                  <ExportButtons path={`/v1/matters/${matter.id}/findings/export`} name={`${matter.name}, findings`} />
                  <label className="flex items-center gap-1.5 text-soft">
                    <input
                      type="checkbox"
                      checked={openOnly}
                      onChange={(e) => setOpenOnly(e.target.checked)}
                      className="accent-act"
                    />
                    Not reviewed only
                  </label>
                  <label className="flex items-center gap-1.5 rounded border border-line px-2 py-1.5 font-medium">
                    <ArrowUpDown size={13} aria-hidden />
                    <span className="sr-only">Order</span>
                    <select
                      value={order}
                      onChange={(e) => setOrder(e.target.value as Order)}
                      className="bg-page text-ink"
                    >
                      <option value="serious">Most serious</option>
                      <option value="date">Earliest date</option>
                    </select>
                  </label>
                </div>
              </div>
              {shown.length === 0 ? (
                <p className="text-soft">No finding matches.</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full min-w-[620px] border-collapse">
                    <thead>
                      <tr>
                        {head("Date to check")}
                        {head("Found by", "w-[130px]")}
                        {head("Next step", "w-[150px]")}
                        <th scope="col" className="w-[170px] border-b border-line">
                          <span className="sr-only">Your review</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((f) => (
                        <tr key={f.id} className={`align-top ${f.review === "dismissed" ? "opacity-60" : ""}`}>
                          <td className="border-b border-line px-2 py-3">
                            <div className="flex gap-3">
                              <span
                                aria-hidden="true"
                                className="flex size-6 shrink-0 items-center justify-center rounded bg-gap-bg text-gap"
                              >
                                <Flag size={12} />
                              </span>
                              <div>
                                <p className="m-0 font-medium">
                                  {findingWords[f.kind].title}:{" "}
                                  {f.timeLimit ? (
                                    <span className="italic">{ending(f.timeLimit)}</span>
                                  ) : (
                                    f.date && when(f.date)
                                  )}
                                  {f.timeLimit?.ends && (
                                    <span className="ml-2">
                                      <Label look="open">Worked out, not in the file</Label>
                                    </span>
                                  )}
                                </p>
                                <p className="my-0.5">{textOf(f)?.sentence}</p>
                                {f.timeLimit && <Counting limit={f.timeLimit} can={canEdit} />}
                                {textOf(f) && <SourceLink date={textOf(f)!} onOpen={setSource} />}
                              </div>
                            </div>
                          </td>
                          <td className="border-b border-line px-2 py-3 text-soft">Chronology</td>
                          <td className="border-b border-line px-2 py-3">
                            {f.review === "open" && (
                              <span title={nextOf(f).next}>
                                <Label look="warn">{nextOf(f).short}</Label>
                              </span>
                            )}
                          </td>
                          <td className="border-b border-line px-2 py-2.5">
                            <div className="flex justify-end">
                              <Decide
                                review={f.review}
                                can={canEdit}
                                confirm={!f.timeLimit || canConfirm(f.timeLimit)}
                                onChange={(to) => review.mutate({ finding: f, to })}
                              />
                            </div>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </div>
      </main>
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}
