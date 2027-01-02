import {
  agents,
  read,
  research,
  type TechnicalModels,
  type TechnicalQuestion,
  type TechnicalQuestions,
  type TechnicalTask,
  type TechnicalTasks,
  type WorkStage,
} from "@legalai/api-client";
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Fragment, useState, type ReactNode } from "react";
import { jobName } from "./usage";
import { Button, ErrorNote, Eyebrow, Label, type Look, Waiting } from "./ui";

type State = TechnicalQuestion["state"] | TechnicalTask["state"];
const states: Record<State, [string, Look]> = {
  running: ["Running", "open"],
  working: ["Working", "open"],
  waiting: ["Waiting for the lawyer", "warn"],
  answered: ["Answered", "ok"],
  nothing_found: ["Nothing found", "plain"],
  refused: ["Refused", "warn"],
  needs_confirmation: ["Asked to confirm", "warn"],
  stopped: ["Stopped", "plain"],
  failed: ["Failed", "gap"],
};
const tools: Record<string, string> = {
  list_files: "List the files",
  search_files: "Search the files",
  read_file: "Read a file",
  review_files: "Ask many files",
  search_law: "Search the law",
  read_judgment: "Read a judgment",
  check_later_treatment: "Check later treatment",
  map_section: "Match old and new sections",
  read_section: "Read a section",
  list_dates: "List the dates",
  related_files: "Look up related files",
  search_library: "Search the firm library",
  read_library_item: "Read a library item",
  update_plan: "Update the plan",
  propose_plan: "Show the plan",
  ask_lawyer: "Ask the lawyer",
  unknown: "A tool that does not exist",
};
const toolName = (t: string) => tools[t] ?? t.replaceAll("_", " ").replace(/^./, (c) => c.toUpperCase());
const whole = (n: number) => n.toLocaleString("en-IN");
const when = new Intl.DateTimeFormat("en-IN", {
  dateStyle: "medium",
  timeStyle: "short",
  hour12: false,
  timeZone: "Asia/Kolkata",
});
const seconds = (s: number) => {
  if (s < 60) return `${s.toFixed(1)} s`;
  const all = Math.round(s);
  return all < 3600
    ? `${Math.floor(all / 60)} min ${all % 60} s`
    : `${Math.floor(all / 3600)} h ${Math.floor((all % 3600) / 60)} min`;
};
const add = (stages: WorkStage[], of: (s: WorkStage) => number) => stages.reduce((n, s) => n + of(s), 0);
/** What the calls cost, as far as they have a price. It never guesses one. */
const cost = (stages: WorkStage[]) => {
  const calls = add(stages, (s) => s.calls);
  const unpriced = add(stages, (s) => s.unpriced);
  if (!calls) return "–";
  if (unpriced === calls) return "No price set";
  const dollars = add(stages, (s) => s.dollars);
  const shown = dollars > 0 && dollars < 0.01 ? "under $0.01" : `$${dollars.toFixed(2)}`;
  return unpriced ? `${shown}, and ${whole(unpriced)} without a price` : shown;
};

type Row = {
  id: string;
  at: string;
  finishedAt?: string;
  state: State;
  person: string;
  matter: string;
  client: string;
  restricted: boolean;
  waited: number;
  toolCalls: number;
  toolsFailed: number;
  repairs: string[];
  stages: WorkStage[];
  tools: TechnicalTask["tools"];
};
const count = (n: number, one: string, many: string) => (n ? [`${whole(n)} ${n === 1 ? one : many}`] : []);
const ofQuestion = (q: TechnicalQuestion): Row => ({
  ...q,
  waited: 0,
  toolCalls: 0,
  toolsFailed: 0,
  tools: [],
  repairs: [...(q.retried ? ["written again"] : []), ...count(q.removed, "paragraph left out", "paragraphs left out")],
});
const ofTask = (t: TechnicalTask): Row => ({
  ...t,
  waited: t.waitedSeconds,
  toolCalls: t.tools.reduce((n, x) => n + x.calls, 0),
  toolsFailed: t.tools.reduce((n, x) => n + x.failed, 0),
  repairs: [
    ...count(t.repaired, "point repaired", "points repaired"),
    ...count(t.removed, "paragraph left out", "paragraphs left out"),
  ],
});

type View = "questions" | "tasks" | "models";
/** Figures about the firm's questions, for its admins. It has no words to show: the server sends none. */
export function Technical() {
  const [view, setView] = useState<View>("questions");
  return (
    <>
      <p className="mt-0 mb-4 max-w-[680px] text-soft">
        What each question took: time, tools, tokens and cost. It never shows a question or an answer. The person who
        asked can open those from their own thread.
      </p>
      <div role="group" aria-label="What to look at" className="mb-4 flex flex-wrap gap-4">
        {(
          [
            ["questions", "Quick answers"],
            ["tasks", "Longer tasks"],
            ["models", "Models"],
          ] as const
        ).map(([k, name]) => (
          <button
            key={k}
            type="button"
            aria-pressed={view === k}
            onClick={() => setView(k)}
            className={`cursor-pointer border-0 bg-transparent p-0 ${view === k ? "font-medium text-ink underline underline-offset-4" : "text-soft hover:text-ink"}`}
          >
            {name}
          </button>
        ))}
      </div>
      {view === "models" ? <Models /> : <Work key={view} tasks={view === "tasks"} />}
    </>
  );
}

type Pages = { rows: Row[]; more: boolean; figures: boolean };
function Work({ tasks }: { tasks: boolean }) {
  const [state, setState] = useState<State>();
  const [open, setOpen] = useState<string>();
  const list = useInfiniteQuery<Pages, Error, { pages: Pages[] }, unknown[], string | undefined>({
    queryKey: ["technical", tasks, state],
    initialPageParam: undefined,
    placeholderData: keepPreviousData,
    queryFn: async ({ pageParam: before }) => {
      if (tasks) {
        const query = { before, state: state as TechnicalTask["state"] | undefined };
        const got: TechnicalTasks = await read(agents.GET("/v1/technical/tasks", { params: { query } }));
        return { rows: got.tasks.map(ofTask), more: got.more, figures: got.figures };
      }
      const query = { before, state: state as TechnicalQuestion["state"] | undefined };
      const got: TechnicalQuestions = await read(research.GET("/v1/technical/questions", { params: { query } }));
      return { rows: got.questions.map(ofQuestion), more: got.more, figures: got.figures };
    },
    getNextPageParam: (last) => (last.more ? last.rows.at(-1)?.id : undefined),
  });
  const rows = list.data?.pages.flatMap((p) => p.rows) ?? [];
  const missing = list.data?.pages.some((p) => !p.figures);
  const choices = (Object.keys(states) as State[]).filter((s) =>
    tasks ? s !== "running" : s !== "working" && s !== "waiting",
  );
  return (
    <>
      <label className="mb-4 block w-fit text-[13px] text-soft">
        State
        <select
          value={state ?? ""}
          onChange={(e) => setState((e.target.value || undefined) as State | undefined)}
          className="mt-1 block rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink"
        >
          <option value="">All</option>
          {choices.map((s) => (
            <option key={s} value={s}>
              {states[s][0]}
            </option>
          ))}
        </select>
      </label>
      {list.isPending && <Waiting>Loading the figures…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {missing && (
        <p className="text-[13px] text-warn">
          The model gateway did not answer, so tokens, cost and models are missing here.
        </p>
      )}
      {list.data && rows.length === 0 && <p className="text-soft">Nothing to show.</p>}
      {rows.length > 0 && (
        <div className="overflow-x-auto" aria-busy={list.isPlaceholderData}>
          <table className="w-full border-collapse text-[13px]">
            <thead>
              <tr className="border-b border-line text-left text-soft">
                <th className="py-2 pr-3 font-medium">When</th>
                <th className="pr-3 font-medium">Who and matter</th>
                <th className="pr-3 font-medium">State</th>
                <th className="pr-3 text-right font-medium">Time</th>
                {tasks && <th className="pr-3 text-right font-medium whitespace-nowrap">Tool calls</th>}
                <th className="pr-3 font-medium">Repairs</th>
                <th className="pr-3 text-right font-medium whitespace-nowrap">Tokens in · out</th>
                <th className="text-right font-medium">Cost</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <Fragment key={r.id}>
                  <tr className={`align-top ${open === r.id ? "" : "border-b border-line"}`}>
                    <td className="py-2 pr-3 whitespace-nowrap tabular-nums">
                      <button
                        type="button"
                        aria-expanded={open === r.id}
                        onClick={() => setOpen(open === r.id ? undefined : r.id)}
                        className="cursor-pointer border-0 bg-transparent p-0 text-left text-ink underline decoration-line underline-offset-2"
                      >
                        {when.format(new Date(r.at))}
                      </button>
                    </td>
                    <td className="py-2 pr-3">
                      {r.person}
                      <span className="block text-soft">
                        {r.restricted ? "A restricted matter" : `${r.matter}, ${r.client}`}
                      </span>
                    </td>
                    <td className="py-2 pr-3">
                      <Label look={states[r.state][1]}>{states[r.state][0]}</Label>
                    </td>
                    <td className="py-2 pr-3 text-right whitespace-nowrap tabular-nums">
                      {r.finishedAt ? seconds(took(r, r.finishedAt)) : "–"}
                    </td>
                    {tasks && (
                      <td className="py-2 pr-3 text-right tabular-nums">
                        {whole(r.toolCalls)}
                        {r.toolsFailed > 0 && <span className="block text-gap">{whole(r.toolsFailed)} failed</span>}
                      </td>
                    )}
                    <td className="py-2 pr-3">{r.repairs.join(", ") || "None"}</td>
                    <td className="py-2 pr-3 text-right whitespace-nowrap tabular-nums">
                      {r.stages.length
                        ? `${whole(add(r.stages, (s) => s.inputTokens))} · ${whole(add(r.stages, (s) => s.outputTokens))}`
                        : "–"}
                    </td>
                    <td className="py-2 text-right tabular-nums">{cost(r.stages)}</td>
                  </tr>
                  {open === r.id && (
                    <tr className="border-b border-line">
                      <td colSpan={tasks ? 8 : 7} className="pb-5">
                        <Details row={r} tasks={tasks} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {list.hasNextPage && (
        <div className="mt-4">
          <Button quiet disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
            {list.isFetchingNextPage ? "Loading…" : "Show older"}
          </Button>
        </div>
      )}
    </>
  );
}
/** Seconds of work, without the time it waited for the lawyer. */
const took = (r: Row, end: string) => Math.max(0, (Date.parse(end) - Date.parse(r.at)) / 1000 - r.waited);

function Details({ row, tasks }: { row: Row; tasks: boolean }) {
  const models = new Map<string, WorkStage[]>();
  for (const s of row.stages) models.set(s.model, [...(models.get(s.model) ?? []), s]);
  return (
    <div className="grid gap-5 border-l border-line pl-4">
      {row.waited > 0 && (
        <p className="m-0 text-soft">It also waited {seconds(row.waited)} for the lawyer, which is not in its time.</p>
      )}
      <Stages title="By stage" lines={row.stages.map((s) => [`${jobName(s.job)}, ${s.model}`, [s]])} />
      <Stages title="By model" lines={[...models]} />
      {tasks && (
        <section>
          <Eyebrow as="h3">By tool</Eyebrow>
          {row.tools.length === 0 ? (
            <p className="m-0 mt-1 text-soft">It used no tool.</p>
          ) : (
            <Lines heads={["Tool", "Calls", "Failed"]}>
              {row.tools.map((t) => (
                <Line key={t.tool} name={toolName(t.tool)} figures={[whole(t.calls), whole(t.failed)]} />
              ))}
            </Lines>
          )}
        </section>
      )}
    </div>
  );
}

function Stages({ title, lines }: { title: string; lines: [string, WorkStage[]][] }) {
  return (
    <section>
      <Eyebrow as="h3">{title}</Eyebrow>
      {lines.length === 0 ? (
        <p className="m-0 mt-1 text-soft">No model call is recorded.</p>
      ) : (
        <Lines
          heads={["", "Calls", "Failed", "Tried again", "Tokens in", "From the cache", "Tokens out", "Time", "Cost"]}
        >
          {lines.map(([name, stages]) => (
            <Line
              key={name}
              name={name}
              figures={[
                whole(add(stages, (s) => s.calls)),
                whole(add(stages, (s) => s.failed)),
                whole(add(stages, (s) => s.repeats)),
                whole(add(stages, (s) => s.inputTokens)),
                whole(add(stages, (s) => s.cachedTokens)),
                whole(add(stages, (s) => s.outputTokens)),
                seconds(add(stages, (s) => s.ms) / 1000),
                cost(stages),
              ]}
            />
          ))}
        </Lines>
      )}
    </section>
  );
}

const Lines = ({ heads, children }: { heads: string[]; children: ReactNode }) => (
  <table className="mt-1 border-collapse">
    <thead>
      <tr className="text-soft">
        {heads.map((h, i) => (
          <th key={h} className={`py-1 pr-5 font-medium ${i ? "text-right" : "text-left"}`}>
            {h || <span className="sr-only">Name</span>}
          </th>
        ))}
      </tr>
    </thead>
    <tbody>{children}</tbody>
  </table>
);
const Line = ({ name, figures }: { name: string; figures: string[] }) => (
  <tr className="border-t border-line">
    <td className="py-1 pr-5">{name}</td>
    {figures.map((f, i) => (
      <td key={i} className="py-1 pr-5 text-right whitespace-nowrap tabular-nums">
        {f}
      </td>
    ))}
  </tr>
);

function Models() {
  const got = useQuery<TechnicalModels>({
    queryKey: ["technical-models"],
    queryFn: () => read(research.GET("/v1/technical/models")),
  });
  if (got.isPending) return <Waiting>Loading the models…</Waiting>;
  if (got.error) return <ErrorNote error={got.error} retry={() => void got.refetch()} />;
  return (
    <>
      <p className="mt-0 mb-3 max-w-[680px] text-[13px] text-soft">
        Which model does each kind of work in this installation. This is set in its settings file and cannot be changed
        here.
      </p>
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-[13px]">
          <thead>
            <tr className="border-b border-line text-left text-soft">
              <th className="py-2 pr-3 font-medium">Kind of work</th>
              <th className="pr-3 font-medium">Model</th>
              <th className="pr-3 font-medium">When it is busy</th>
              <th className="pr-3 text-right font-medium">Most it reads</th>
              <th className="text-right font-medium">Most it writes</th>
            </tr>
          </thead>
          <tbody>
            {got.data.models.map((m) => (
              <tr key={m.job} className="border-b border-line align-top">
                <td className="py-2 pr-3">{jobName(m.job)}</td>
                <td className="py-2 pr-3">
                  {m.provider === "none" ? (
                    <span className="text-soft">Switched off</span>
                  ) : (
                    <>
                      {m.model} <span className="text-soft">{m.provider}</span>
                    </>
                  )}
                </td>
                <td className="py-2 pr-3">{m.fallback ? `The model for: ${jobName(m.fallback)}` : "It waits"}</td>
                <td className="py-2 pr-3 text-right tabular-nums">{m.contextTokens ? whole(m.contextTokens) : "–"}</td>
                <td className="py-2 text-right tabular-nums">{m.maxOutputTokens ? whole(m.maxOutputTokens) : "–"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
