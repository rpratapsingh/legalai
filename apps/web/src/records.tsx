import {
  type ModelCall,
  type ModelCallList,
  type ModelCallSummary,
  type Matter,
  read,
  research,
} from "@legalai/api-client";
import { keepPreviousData, useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState, type ReactNode } from "react";
import { called, usePeople } from "./access";
import { jobName } from "./usage";
import { Button, Eyebrow, Label, type Look, ErrorNote, Waiting } from "./ui";

/** Who may read the record of model calls: the matter's owners and editors. */
export const mayReadRecord = (p: Matter) => p.role === "owner" || p.role === "editor";

const works: Record<string, string> = {
  file: "Reading a file",
  question: "Question",
  task: "Longer task",
  part_talk: "Part of a task",
  table: "Table",
  draft: "Draft",
  contract: "Contract review",
  problems: "Looking for problems",
  run: "Dates",
};
export const workName = (work: string) => {
  const k = work.split(":")[0] ?? "";
  return works[k] ?? (k || "Other");
};
const outcomes: Record<ModelCallSummary["outcome"], [string, Look]> = {
  ok: ["Done", "ok"],
  failed: ["Failed", "gap"],
  declined: ["Declined", "warn"],
  cut_short: ["Cut short", "warn"],
  running: ["Running", "open"],
};
const when = new Intl.DateTimeFormat("en-IN", {
  dateStyle: "medium",
  timeStyle: "medium",
  hour12: false,
  timeZone: "Asia/Kolkata",
});
const kinds = Object.keys(works);

/** A link from a piece of work to the record of its model calls. */
export function RecordLink({ matter, work }: { matter: Matter; work: string }) {
  if (!mayReadRecord(matter)) return null;
  return (
    <Link
      to="/matters/$matterId/record"
      params={{ matterId: matter.id }}
      search={{ work }}
      className="text-[13px] text-soft underline decoration-line underline-offset-2 hover:text-ink"
    >
      How this was made
    </Link>
  );
}

/** Every model call made for this matter, with exactly what was sent and what came back. */
export function ModelRecord({ matter, work }: { matter: Matter; work?: string }) {
  const people = usePeople();
  const [kind, setKind] = useState("");
  const [open, setOpen] = useState<string>();
  const only = work;
  const list = useInfiniteQuery<ModelCallList, Error, { pages: ModelCallList[] }, unknown[], string | undefined>({
    queryKey: ["model-calls", matter.id, only],
    initialPageParam: undefined,
    placeholderData: keepPreviousData,
    queryFn: ({ pageParam: before }) =>
      read(
        research.GET("/v1/matters/{matterId}/model-calls", {
          params: { path: { matterId: matter.id }, query: { work: only, before } },
        }),
      ),
    getNextPageParam: (last) => (last.calls.length === 50 ? last.calls.at(-1)?.id : undefined),
  });
  const calls = (list.data?.pages.flatMap((p) => p.calls) ?? []).filter((c) => !kind || c.work.startsWith(`${kind}:`));
  const who = (id: string) => {
    const p = people.data?.find((x) => x.id === id);
    return p ? called(p) : "Someone";
  };
  if (open) return <CallView matter={matter} id={open} who={who} onBack={() => setOpen(undefined)} />;
  return (
    <>
      <p className="mt-0 mb-4 max-w-[680px] text-soft">
        Every call to an AI model for this matter: what was sent, exactly as sent, and what came back. Only the matter's
        owners and editors see this, and opening a call is written to the activity log.
      </p>
      <div className="mb-4 flex flex-wrap items-end gap-3">
        {work ? (
          <p className="m-0 text-[13px]">
            Only: <Label>{workName(work)}</Label>{" "}
            <Link to="/matters/$matterId/record" params={{ matterId: matter.id }} className="ml-2 text-soft">
              Show every call
            </Link>
          </p>
        ) : (
          <label className="block text-[13px] text-soft">
            For
            <select
              value={kind}
              onChange={(e) => setKind(e.target.value)}
              className="mt-1 block rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink"
            >
              <option value="">Everything</option>
              {kinds.map((k) => (
                <option key={k} value={k}>
                  {works[k]}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      {list.isPending && <Waiting>Loading the record…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {!list.isPending && !list.error && calls.length === 0 && (
        <p className="text-soft">
          No model call to show for this. The calls that wrote somebody's own document are shown only to them.
        </p>
      )}
      {calls.length > 0 && (
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-[13px]">
            <thead>
              <tr className="border-b border-line text-left text-soft">
                <th className="py-2 pr-3 font-medium">When</th>
                <th className="pr-3 font-medium">Who</th>
                <th className="pr-3 font-medium">For</th>
                <th className="pr-3 font-medium">What the model did</th>
                <th className="pr-3 text-right font-medium">Tokens in · out</th>
                <th className="pr-3 text-right font-medium">Time</th>
                <th className="font-medium">Result</th>
              </tr>
            </thead>
            <tbody>
              {calls.map((c) => (
                <tr key={c.id} className="border-b border-line align-top">
                  <td className="py-2 pr-3 whitespace-nowrap tabular-nums">
                    <button
                      type="button"
                      onClick={() => setOpen(c.id)}
                      className="cursor-pointer text-left text-ink underline decoration-line underline-offset-2"
                    >
                      {when.format(new Date(c.at))}
                    </button>
                  </td>
                  <td className="pr-3 py-2">{who(c.personId)}</td>
                  <td className="pr-3 py-2">{workName(c.work)}</td>
                  <td className="pr-3 py-2">
                    {jobName(c.job)}
                    <span className="block text-soft">{c.model}</span>
                  </td>
                  <td className="pr-3 py-2 text-right tabular-nums">
                    {c.inputTokens.toLocaleString("en-IN")} · {c.outputTokens.toLocaleString("en-IN")}
                  </td>
                  <td className="pr-3 py-2 text-right tabular-nums">{(c.ms / 1000).toFixed(1)} s</td>
                  <td className="py-2">
                    <Label look={outcomes[c.outcome][1]}>{outcomes[c.outcome][0]}</Label>
                    {c.erased && <span className="block text-soft">File erased</span>}
                  </td>
                </tr>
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

const Block = ({ title, children }: { title: string; children: ReactNode }) => (
  <section className="mt-6">
    <Eyebrow as="h3" className="mb-2">
      {title}
    </Eyebrow>
    {children}
  </section>
);
const Text = ({ children }: { children: string }) => (
  <pre className="m-0 max-h-[420px] overflow-auto rounded border border-line bg-side p-3 font-mono text-[12px] leading-relaxed whitespace-pre-wrap break-words">
    {children || "(empty)"}
  </pre>
);

/** One call: everything that went in, in the order it was sent, then what came back. */
function CallView({
  matter,
  id,
  who,
  onBack,
}: {
  matter: Matter;
  id: string;
  who: (id: string) => string;
  onBack: () => void;
}) {
  const call = useQuery<ModelCall>({
    queryKey: ["model-call", id],
    queryFn: () =>
      read(
        research.GET("/v1/matters/{matterId}/model-calls/{callId}", {
          params: { path: { matterId: matter.id, callId: id } },
        }),
      ),
  });
  const save = () => {
    const blob = new Blob([JSON.stringify(call.data, null, 2)], { type: "application/json" });
    const a = Object.assign(document.createElement("a"), {
      href: URL.createObjectURL(blob),
      download: `${matter.name}, model call ${id}.json`,
    });
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <>
      <div className="mb-4 flex items-center justify-between gap-3">
        <Button quiet onClick={onBack}>
          Back to every call
        </Button>
        {call.data && (
          <Button quiet onClick={save}>
            Save this record
          </Button>
        )}
      </div>
      {call.isPending && <Waiting>Opening the call…</Waiting>}
      {call.error && <ErrorNote error={call.error} retry={() => void call.refetch()} />}
      {call.data &&
        (({ summary: s, ...c }) => (
          <>
            <dl className="m-0 grid grid-cols-[160px_1fr] gap-x-4 gap-y-1.5 text-[13px]">
              <dt className="text-soft">When</dt>
              <dd className="m-0 tabular-nums">{when.format(new Date(s.at))}</dd>
              <dt className="text-soft">Who</dt>
              <dd className="m-0">{who(s.personId)}</dd>
              <dt className="text-soft">For</dt>
              <dd className="m-0">{workName(s.work)}</dd>
              <dt className="text-soft">What the model did</dt>
              <dd className="m-0">{jobName(s.job)}</dd>
              <dt className="text-soft">Model</dt>
              <dd className="m-0">
                {s.model} <span className="text-soft">by {s.provider}</span>
              </dd>
              <dt className="text-soft">Tokens</dt>
              <dd className="m-0 tabular-nums">
                {s.inputTokens.toLocaleString("en-IN")} in, {s.outputTokens.toLocaleString("en-IN")} out
                {s.cachedTokens > 0 && `, ${s.cachedTokens.toLocaleString("en-IN")} from the cache`}
              </dd>
              <dt className="text-soft">Time</dt>
              <dd className="m-0 tabular-nums">
                {(s.ms / 1000).toFixed(1)} s, {s.attempts} {s.attempts === 1 ? "attempt" : "attempts"}
              </dd>
              <dt className="text-soft">Result</dt>
              <dd className="m-0">
                <Label look={outcomes[s.outcome][1]}>{outcomes[s.outcome][0]}</Label>
              </dd>
              <dt className="text-soft">Reference</dt>
              <dd className="m-0 font-mono text-[12px] select-all">{s.reference || "none"}</dd>
              <dt className="text-soft">Fingerprint of the prompt</dt>
              <dd className="m-0 font-mono text-[12px] break-all select-all">{c.promptSha256 || "none"}</dd>
            </dl>
            {s.erased && (
              <p role="note" className="mt-4 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
                A file this call read was erased. Its words, the conversation and the reply were erased with it. The
                rest is as it was.
              </p>
            )}
            {s.kind === "embed" ? (
              <p className="mt-6 text-soft">
                This call turned text into numbers for searching. Its texts are not kept, because they are passages of
                files or the question itself.
              </p>
            ) : (
              <>
                <Block title="Instructions, as sent">
                  <Text>{c.instructions}</Text>
                </Block>
                <Block title={`Sources, as sent · ${c.sources.length}`}>
                  {c.sources.length === 0 ? (
                    <p className="m-0 text-soft">None.</p>
                  ) : (
                    c.sources.map((src) => (
                      <div key={src.label} className="mb-3">
                        <p className="m-0 mb-1 text-[13px]">
                          <span className="font-medium">{src.label}</span>{" "}
                          <span className="text-soft">
                            {src.passageId ? "from a file of this matter" : "public law or the work so far"}
                          </span>
                        </p>
                        <Text>{src.text}</Text>
                      </div>
                    ))
                  )}
                </Block>
                <Block title="Conversation, as sent">
                  <Text>{c.turns.map((t) => JSON.stringify(t, null, 2)).join("\n\n")}</Text>
                </Block>
                {c.tools.length > 0 && (
                  <Block title="Tools the model could ask for">
                    <Text>{c.tools.map((t) => String(t.name ?? "")).join(", ")}</Text>
                  </Block>
                )}
                {c.jsonSchema && (
                  <Block title="Shape the reply had to have">
                    <Text>{c.jsonSchema}</Text>
                  </Block>
                )}
                <Block title="What came back">
                  <Text>{c.reply}</Text>
                </Block>
                {c.replyCalls.length > 0 && (
                  <Block title="Tools the model asked for">
                    <Text>{JSON.stringify(c.replyCalls, null, 2)}</Text>
                  </Block>
                )}
                <Block title="Settings">
                  <Text>{JSON.stringify(c.settings, null, 2)}</Text>
                </Block>
              </>
            )}
          </>
        ))(call.data)}
    </>
  );
}
