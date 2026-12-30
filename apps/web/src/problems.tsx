import { agents, type Problem, type ProblemList, type Matter, read, type Source } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type ReactNode, useState } from "react";
import { canEdit, gone } from "./data";
import { ExportButtons } from "./export";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, Flag, Label, type Look, ErrorNote, Search, Waiting } from "./ui";

const kinds: Record<Problem["kind"], { name: string; next: string }> = {
  risk: { name: "Risk", next: "Decide what to do about it" },
  missing_paper: { name: "Paper not here", next: "Ask for it, or add it" },
  contradiction: { name: "Contradiction", next: "Find out which is right" },
};
const levels: Record<Problem["serious"], { name: string; look: Look }> = {
  high: { name: "High", look: "gap" },
  medium: { name: "Medium", look: "warn" },
  low: { name: "Low", look: "plain" },
};

/** The problems to show, for what was typed and chosen. The server sorts them. */
export function choose(all: Problem[], words: string, openOnly: boolean): Problem[] {
  const w = words.trim().toLowerCase();
  return all.filter(
    (i) =>
      (!openOnly || i.review === "open") &&
      (!w ||
        [i.title, kinds[i.kind].name, ...i.sources.flatMap((s) => [s.title, s.quote])]
          .join(" ")
          .toLowerCase()
          .includes(w)),
  );
}

export function Problems({ matter, switcher }: { matter: Matter; switcher?: ReactNode }) {
  const cache = useQueryClient();
  const key = ["problems", matter.id],
    params = { path: { matterId: matter.id } },
    edit = canEdit(matter);
  const [source, setSource] = useState<Source>();
  const [words, setWords] = useState("");
  const [openOnly, setOpenOnly] = useState(false);
  const list = useQuery<ProblemList>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/problems", { params })),
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.run?.status === "working" ? 2000 : false),
  });
  const settle = () => cache.invalidateQueries({ queryKey: key });
  const look = useMutation({
    mutationFn: () =>
      read(agents.POST("/v1/matters/{matterId}/problems", { params, body: { id: crypto.randomUUID() } })),
    onSuccess: settle,
  });
  const stop = useMutation({
    mutationFn: (runId: string) => read(agents.POST("/v1/problem-runs/{runId}/stop", { params: { path: { runId } } })),
    onSuccess: settle,
  });
  const review = useMutation({
    mutationFn: ({ id, to }: { id: string; to: Problem["review"] }) =>
      read(agents.PUT("/v1/problems/{itemId}/review", { params: { path: { itemId: id } }, body: { review: to } })),
    onSuccess: settle,
  });
  const run = list.data?.run,
    working = run?.status === "working",
    all = list.data?.problems ?? [],
    shown = choose(all, words, openOnly);
  const head = (text: string, wide = "") => (
    <th scope="col" className={`border-b border-line px-2 pb-2 text-left align-bottom ${wide}`}>
      <Eyebrow as="p">{text}</Eyebrow>
    </th>
  );
  return (
    <div className="flex min-h-0 flex-1">
      <main className="flex-1 overflow-y-auto px-5 py-7 md:px-9">
        <div className="mx-auto max-w-[960px]">
          {switcher}
          <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="m-0 text-base font-semibold">Problems</h2>
              <p className="m-0 text-sm text-soft">
                Risks, papers that are mentioned and not among the files, and statements that cannot both be true.
              </p>
            </div>
            <div className="flex items-center gap-2">
              {all.length > 0 && (
                <ExportButtons path={`/v1/matters/${matter.id}/findings/export`} name={`${matter.name}, findings`} />
              )}
              {edit &&
                list.isSuccess &&
                (working ? (
                  <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate(run.id)}>
                    Stop
                  </Button>
                ) : (
                  <Button disabled={look.isPending} onClick={() => look.mutate()}>
                    {run ? "Look again" : "Look for problems"}
                  </Button>
                ))}
            </div>
          </div>
          {(look.error ?? stop.error ?? review.error) && <ErrorNote error={look.error ?? stop.error ?? review.error} />}
          {run && (
            <p role="status" className="mt-0 mb-4 text-[13px] text-soft">
              {working
                ? run.files === 0
                  ? "Starting…"
                  : run.filesDone < run.files
                    ? `Reading files: ${run.filesDone} of ${run.files} done`
                    : "Comparing the files with each other…"
                : run.status === "failed"
                  ? run.problem || "The last search did not finish. Look again."
                  : run.status === "stopped"
                    ? `Stopped after ${run.filesDone} of ${run.files} files. ${run.problem}`
                    : run.problem || `Read ${run.files} ${run.files === 1 ? "file" : "files"}.`}
              {run.notRead.length > 0 && (
                <span className="block text-warn">Could not be read: {run.notRead.join(", ")}.</span>
              )}
              {run.leftOut > 0 && (
                <span className="block text-warn">
                  {run.leftOut} statements were not compared, because there were too many.
                </span>
              )}
            </p>
          )}
          {list.isPending && <Waiting>Loading findings…</Waiting>}
          {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
          {list.isSuccess && all.length === 0 && !working && (
            <p className="text-soft">
              {run?.status === "done" && !run.problem
                ? "Nothing was found. That does not show that there are no problems."
                : edit
                  ? "Nothing yet."
                  : "Nobody has looked for problems yet."}
            </p>
          )}
          {all.length > 0 && (
            <>
              <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
                <label className="flex w-full max-w-[310px] items-center gap-2 rounded border border-line px-2.5 py-1.5 text-soft focus-within:border-soft">
                  <Search size={14} aria-hidden />
                  <input
                    type="search"
                    aria-label="Search problems"
                    placeholder="Search problems"
                    value={words}
                    onChange={(e) => setWords(e.target.value)}
                    className="min-w-0 flex-1 bg-transparent text-ink outline-none placeholder:text-soft"
                  />
                </label>
                <label className="flex items-center gap-1.5 text-[13px] text-soft">
                  <input
                    type="checkbox"
                    checked={openOnly}
                    onChange={(e) => setOpenOnly(e.target.checked)}
                    className="accent-act"
                  />
                  Not reviewed only
                </label>
              </div>
              {shown.length === 0 ? (
                <p className="text-soft">No problem matches.</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full min-w-[620px] border-collapse">
                    <thead>
                      <tr>
                        {head("Problem")}
                        {head("Serious", "w-[90px]")}
                        {head("Next step", "w-[150px]")}
                        <th scope="col" className="w-[180px] border-b border-line">
                          <span className="sr-only">Your review</span>
                        </th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((i) => (
                        <tr key={i.id} className={`align-top ${i.review === "dismissed" ? "opacity-60" : ""}`}>
                          <td className="border-b border-line px-2 py-3">
                            <div className="flex gap-3">
                              <span
                                aria-hidden="true"
                                className="flex size-6 shrink-0 items-center justify-center rounded bg-gap-bg text-gap"
                              >
                                <Flag size={12} />
                              </span>
                              <div className="min-w-0">
                                <p className="m-0 font-medium">{i.title}</p>
                                <p className="m-0 text-[13px] text-soft">
                                  {kinds[i.kind].name}
                                  {i.foundBy === "agent" && ", found by the agent in a thread"}
                                  {i.foundBy === "lawyer" && ", added by a lawyer"}
                                </p>
                                {i.sources.map((s, n) => (
                                  <p key={n} className="m-0 mt-1.5 text-[13px] wrap-anywhere">
                                    “{s.quote}”{" "}
                                    <button
                                      type="button"
                                      onClick={() =>
                                        setSource({
                                          kind: "file",
                                          passageId: s.passageId,
                                          title: s.title,
                                          citations: [],
                                          decided: "",
                                          paragraph: 0,
                                          page: s.page,
                                        })
                                      }
                                      className="cursor-pointer border-0 bg-transparent p-0 text-left text-ink underline decoration-line underline-offset-2 hover:decoration-ink"
                                    >
                                      {s.title}, page {s.page}
                                    </button>
                                  </p>
                                ))}
                              </div>
                            </div>
                          </td>
                          <td className="border-b border-line px-2 py-3">
                            <Label look={levels[i.serious].look}>{levels[i.serious].name}</Label>
                          </td>
                          <td className="border-b border-line px-2 py-3 text-[13px] text-soft">
                            {i.review !== "dismissed" && (i.answered ? "A file was given for it" : kinds[i.kind].next)}
                          </td>
                          <td className="border-b border-line px-2 py-2.5">
                            <div className="flex justify-end gap-2">
                              {i.review !== "open" ? (
                                <>
                                  <Label look={i.review === "accepted" ? "ok" : "plain"}>
                                    {i.review === "accepted" ? "Accepted" : "Dismissed"}
                                  </Label>
                                  {edit && (
                                    <Button quiet onClick={() => review.mutate({ id: i.id, to: "open" })}>
                                      Undo
                                    </Button>
                                  )}
                                </>
                              ) : edit ? (
                                <>
                                  <Button quiet onClick={() => review.mutate({ id: i.id, to: "accepted" })}>
                                    Accept
                                  </Button>
                                  <Button quiet onClick={() => review.mutate({ id: i.id, to: "dismissed" })}>
                                    Dismiss
                                  </Button>
                                </>
                              ) : (
                                <Label>Not reviewed</Label>
                              )}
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
