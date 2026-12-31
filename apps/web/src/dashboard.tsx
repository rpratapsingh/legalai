import { agents, type Brief, core, type Matter, read, type Source } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { canEdit } from "./data";
import { day } from "./format";
import { MatterDetailsView } from "./matterform";
import { SourcePanel } from "./thread";
import { NeverOutside } from "./outside";
import { CompareMatters } from "./twomatters";
import { Button, Eyebrow, ErrorNote, Label, Waiting } from "./ui";

const done = new Set(["ready", "failed", "needs_password", "duplicate", "unpacked"]);

/** In words a lawyer says: today, tomorrow, in 14 days. */
export function fromToday(iso: string, now = new Date()): string {
  const [y = 0, m = 1, d = 1] = iso.split("-").map(Number);
  const then = Date.UTC(y, m - 1, d);
  const today = Date.UTC(now.getFullYear(), now.getMonth(), now.getDate());
  const n = Math.round((then - today) / 86_400_000);
  return n <= 0 ? "today" : n === 1 ? "tomorrow" : `in ${n} days`;
}

const time = (iso: string) =>
  new Date(iso).toLocaleString("en-IN", { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

/** The matter at a glance: what legalAI found when it last went over the whole matter. */
export function Dashboard({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const params = { path: { matterId: matter.id } };
  const [source, setSource] = useState<Source>();
  const brief = useQuery({
    queryKey: ["brief", matter.id],
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/brief", { params })),
    refetchInterval: (q) => (q.state.data?.state === "working" ? 10_000 : false),
  });
  const files = useQuery({
    queryKey: ["files", matter.id],
    queryFn: async () => (await read(core.GET("/v1/matters/{matterId}/files", { params }))).files,
  });
  const ask = useMutation({
    mutationFn: () => read(agents.POST("/v1/matters/{matterId}/brief", { params, body: { id: crypto.randomUUID() } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["brief", matter.id] }),
  });
  const b = brief.data;
  const list = (files.data ?? []).filter((f) => f.status !== "unpacked");
  const readCount = list.filter((f) => done.has(f.status)).length;
  return (
    <div className="grid gap-8">
      <section>
        <div className="mb-2 flex flex-wrap items-baseline justify-between gap-3">
          <Eyebrow as="h2">Case summary</Eyebrow>
          {canEdit(matter) && (
            <Button quiet disabled={ask.isPending || b?.state === "working"} onClick={() => ask.mutate()}>
              Go over it now
            </Button>
          )}
        </div>
        {brief.isPending && <Waiting>Opening the dashboard…</Waiting>}
        {brief.error && <ErrorNote error={brief.error} retry={() => void brief.refetch()} />}
        {ask.error && <ErrorNote error={ask.error} />}
        {b && <Summary b={b} reading={list.length - readCount} onSource={setSource} />}
      </section>
      {b && (
        <section>
          <Eyebrow as="h2">Next deadlines</Eyebrow>
          {b.deadlines.length === 0 ? (
            <p className="m-0 mt-2 text-soft">No deadline from today on was found in the files.</p>
          ) : (
            <ul className="m-0 mt-2 list-none border-b border-line p-0">
              {b.deadlines.map((d) => (
                <li key={d.id} className="flex flex-wrap items-baseline gap-x-4 gap-y-1 border-t border-line py-2.5">
                  <span className="w-28 shrink-0 font-medium tabular-nums">{day(d.day)}</span>
                  <span className="w-24 shrink-0 text-soft">{fromToday(d.day)}</span>
                  <span className="min-w-0 flex-1">
                    {d.sentence}{" "}
                    <button
                      type="button"
                      className="cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft underline decoration-line underline-offset-2 hover:text-ink"
                      onClick={() =>
                        setSource({
                          kind: "file",
                          passageId: d.passageId,
                          title: d.fileName,
                          citations: [],
                          decided: "",
                          paragraph: 0,
                          page: d.page,
                        })
                      }
                    >
                      {d.fileName}, page {d.page}
                    </button>
                  </span>
                  {d.kind === "time_limit" && <Label look="warn">Worked out by us</Label>}
                  {d.review === "confirmed" && <Label look="ok">Confirmed</Label>}
                </li>
              ))}
            </ul>
          )}
          <p className="m-0 mt-2 text-[13px]">
            <Link to="/matters/$matterId/dates" params={{ matterId: matter.id }} className="text-soft">
              All dates
            </Link>
          </p>
        </section>
      )}
      {b && (
        <section>
          <Eyebrow as="h2">In this matter</Eyebrow>
          <div className="mt-2 grid grid-cols-2 gap-3 sm:grid-cols-3">
            <Tile
              to="/matters/$matterId/review"
              matterId={matter.id}
              n={b.counts.disagreements}
              what="Papers that disagree"
            />
            <Tile
              to="/matters/$matterId/requisitions"
              matterId={matter.id}
              n={b.counts.missing}
              what="Papers named but missing"
            />
            <Tile to="/matters/$matterId/findings" matterId={matter.id} n={b.counts.risks} what="Risks" />
            <Tile to="/matters/$matterId/dates" matterId={matter.id} n={b.counts.dates} what="Dates found" />
            <Tile to="/matters/$matterId/drafts" matterId={matter.id} n={b.counts.drafts} what="Drafts" />
            <Tile
              to="/matters/$matterId/files"
              matterId={matter.id}
              n={readCount}
              what={`of ${list.length} files read`}
            />
          </div>
        </section>
      )}
      <CompareMatters matter={matter} />
      <NeverOutside matter={matter} />
      <MatterDetailsView matter={matter} />
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

function Tile({ to, matterId, n, what }: { to: string; matterId: string; n: number; what: string }) {
  return (
    <Link
      to={to}
      params={{ matterId }}
      className="block rounded border border-line px-3 py-2.5 text-ink no-underline hover:bg-side"
    >
      <span className="block text-xl font-semibold tabular-nums">{n}</span>
      <span className="text-[13px] text-soft">{what}</span>
    </Link>
  );
}

export function Summary({ b, reading, onSource }: { b: Brief; reading: number; onSource: (s: Source) => void }) {
  let state: ReactNode;
  if (b.state === "working")
    state =
      reading > 0
        ? `Waiting for ${reading === 1 ? "1 file" : `${reading} files`} to be read, then legalAI goes over the matter.`
        : "legalAI is going over the matter: the dates, the problems in the files, and this summary.";
  else if (b.state === "failed") state = "The last time legalAI went over the matter, it did not finish.";
  else if (b.finishedAt)
    state = `${b.asked ? "Gone over when asked" : "Gone over by legalAI after files were read"}, ${time(b.finishedAt)}.`;
  return (
    <>
      {state && <p className="m-0 mb-2 text-[13px] text-soft">{state}</p>}
      {b.paragraphs.length === 0 && b.state !== "working" && (
        <p className="m-0 text-soft">
          {b.state === "none"
            ? "Nothing yet. A few minutes after the files are read, legalAI goes over the matter by itself if your firm lets it. You can also ask now."
            : "No summary could be written from the files."}
        </p>
      )}
      {b.paragraphs.map((p, i) => (
        <p key={i} className="m-0 mb-2 max-w-[720px] leading-relaxed">
          {p.text}{" "}
          {p.sources.map((s, n) => (
            <button
              key={s.passageId + String(n)}
              type="button"
              aria-label={`The words in ${s.title}, page ${s.page}`}
              onClick={() =>
                onSource({
                  kind: "file",
                  passageId: s.passageId,
                  title: s.title,
                  citations: [],
                  decided: "",
                  paragraph: 0,
                  page: s.page,
                })
              }
              className="mr-1 cursor-pointer rounded border border-line bg-page px-1 text-[12px] text-soft hover:text-ink"
            >
              {s.title}, p. {s.page}
            </button>
          ))}
        </p>
      ))}
      {(b.removed > 0 || b.hidden > 0) && (
        <p className="m-0 text-[13px] text-soft">
          {b.removed > 0 &&
            `${b.removed === 1 ? "1 point was" : `${b.removed} points were`} left out: no passage in the files backed it. `}
          {b.hidden > 0 &&
            `${b.hidden === 1 ? "1 paragraph is" : `${b.hidden} paragraphs are`} hidden: a file it quotes is in the trash.`}
        </p>
      )}
    </>
  );
}
