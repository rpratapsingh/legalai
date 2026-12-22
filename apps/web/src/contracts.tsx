import {
  agents,
  type ContractCopy,
  type ContractReview,
  type ContractReviewSummary,
  type ContractRule,
  core,
  type MatterFile,
  type LibraryLine,
  type Matter,
  read,
  type Source,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { canEdit, gone } from "./data";
import { ExportButtons, SaveFile } from "./export";
import { day } from "./format";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, Label, type Look, ErrorNote, Waiting } from "./ui";

const newId = () => crypto.randomUUID();
const busy = (r: ContractRule) => r.status === "queued" || r.status === "reading";

export function Contracts({ matter }: { matter: Matter }) {
  const [making, setMaking] = useState(false);
  const list = useQuery<ContractReviewSummary[]>({
    queryKey: ["contracts", matter.id],
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/contract-reviews", { params: { path: { matterId: matter.id } } })))
        .reviews,
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.some((r) => r.working) ? 3000 : false),
  });
  if (making) return <NewReview matter={matter} onCancel={() => setMaking(false)} />;
  return (
    <>
      <div className="mb-4 flex items-start justify-between gap-4">
        <p className="m-0 text-soft">
          Hold a contract against one of your firm's playbooks. Nothing in the contract changes; you decide about every
          edit.
        </p>
        {canEdit(matter) && <Button onClick={() => setMaking(true)}>Review a contract</Button>}
      </div>
      {list.isPending && <Waiting>Loading reviews…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-soft">No contract has been reviewed yet.</p>}
      {!!list.data?.length && (
        <ul className="m-0 list-none border-b border-line p-0">
          {list.data.map((r) => (
            <li key={r.id}>
              <Link
                to="/matters/$matterId/contract-reviews/$reviewId"
                params={{ matterId: matter.id, reviewId: r.id }}
                className="flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
              >
                <span className="min-w-0">
                  <span className="block truncate font-medium">{r.fileName}</span>
                  <span className="text-[13px] text-soft">
                    {r.playbook} · {day(r.createdAt)}
                  </span>
                </span>
                {r.working ? (
                  <Label look="open">
                    {r.done} of {r.rules} checked
                  </Label>
                ) : r.open > 0 ? (
                  <Label look="warn">{r.open} to decide</Label>
                ) : (
                  <Label look="ok">Decided</Label>
                )}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}

function NewReview({ matter, onCancel }: { matter: Matter; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const books = useQuery<LibraryLine[]>({
    queryKey: ["library"],
    queryFn: async () => (await read(core.GET("/v1/library"))).items,
  });
  const files = useQuery({
    queryKey: ["files", matter.id],
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/files", { params: { path: { matterId: matter.id } } }))).files,
  });
  const [id] = useState(newId); // the same review, however often it is sent
  const [file, setFile] = useState("");
  const [book, setBook] = useState("");
  const offered = (books.data ?? []).filter((b) => b.kind === "playbook" && b.live && !b.retired);
  const ready = (files.data ?? []).filter((f) => f.status === "ready");
  const start = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/contract-reviews", {
          params: { path: { matterId: matter.id } },
          body: { id, fileId: file, playbookId: book },
        }),
      ),
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: ["contracts", matter.id] });
      void go({ to: "/matters/$matterId/contract-reviews/$reviewId", params: { matterId: matter.id, reviewId: id } });
    },
  });
  const row = "flex cursor-pointer items-start gap-2 border-t border-line px-1 py-2 hover:bg-side";
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        start.mutate();
      }}
    >
      <h2 className="m-0 mb-4 text-lg font-semibold">Review a contract</h2>
      <Eyebrow as="h3" className="mb-2">
        Contract
      </Eyebrow>
      {files.isPending && <Waiting>Loading files…</Waiting>}
      {files.error && <ErrorNote error={files.error} retry={() => void files.refetch()} />}
      {files.data && ready.length === 0 && <p className="m-0 text-soft">There are no files that can be read yet.</p>}
      <ul className="m-0 max-h-[260px] list-none overflow-y-auto border-b border-line p-0">
        {ready.map((f) => (
          <li key={f.id}>
            <label className={row}>
              <input
                type="radio"
                name="file"
                className="mt-1 accent-act"
                checked={file === f.id}
                onChange={() => setFile(f.id)}
              />
              <span>{f.name}</span>
            </label>
          </li>
        ))}
      </ul>
      <Eyebrow as="h3" className="mt-6 mb-2">
        Playbook
      </Eyebrow>
      {books.isPending && <Waiting>Loading playbooks…</Waiting>}
      {books.error && <ErrorNote error={books.error} retry={() => void books.refetch()} />}
      {books.data && offered.length === 0 && (
        <p className="m-0 text-soft">
          Your firm has no approved playbook yet. Suggest one in the{" "}
          <Link to="/library" className="text-ink">
            firm library
          </Link>
          .
        </p>
      )}
      <ul className="m-0 list-none p-0">
        {offered.map((b) => (
          <li key={b.id}>
            <label className={row}>
              <input
                type="radio"
                name="playbook"
                className="mt-1 accent-act"
                checked={book === b.id}
                onChange={() => setBook(b.id)}
              />
              <span>
                <span className="block font-medium">{b.title}</span>
                <span className="text-[13px] text-soft">{b.about}</span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      {start.error && <ErrorNote error={start.error} />}
      <div className="mt-6 flex items-center gap-3">
        <Button type="submit" disabled={!file || !book || start.isPending}>
          Start the review
        </Button>
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        <span className="text-[13px] text-soft">It reads the whole contract once for each rule.</span>
      </div>
    </form>
  );
}

const looks: Record<ContractRule["status"], { text: string; look: Look }> = {
  queued: { text: "Waiting", look: "plain" },
  reading: { text: "Reading…", look: "open" },
  fits: { text: "Fits", look: "ok" },
  differs: { text: "Differs", look: "warn" },
  missing: { text: "Missing", look: "gap" },
  unclear: { text: "Unclear", look: "warn" },
  failed: { text: "Not checked", look: "gap" },
  stopped: { text: "Stopped", look: "plain" },
};

export function ContractView({ matter, reviewId }: { matter: Matter; reviewId: string }) {
  const cache = useQueryClient();
  const params = { path: { reviewId } };
  const key = ["contract", reviewId];
  const review = useQuery<ContractReview>({
    queryKey: key,
    queryFn: () => read(agents.GET("/v1/contract-reviews/{reviewId}", { params })),
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.working ? 2000 : false),
  });
  const [source, setSource] = useState<Source>();
  const [only, setOnly] = useState(false);
  const settle = () => cache.invalidateQueries({ queryKey: key });
  const stop = useMutation({
    mutationFn: () => read(agents.POST("/v1/contract-reviews/{reviewId}/stop", { params })),
    onSuccess: settle,
  });
  const again = useMutation({
    mutationFn: () => read(agents.POST("/v1/contract-reviews/{reviewId}/again", { params, body: { id: newId() } })),
    onSuccess: settle,
  });
  if (review.isPending)
    return (
      <div className="p-9">
        <Waiting>Opening the review…</Waiting>
      </div>
    );
  if (review.error)
    return (
      <div className="p-9">
        <ErrorNote error={review.error} retry={() => void review.refetch()} />
      </div>
    );
  const c = review.data,
    edit = canEdit(matter);
  const done = c.rules.filter((r) => !busy(r)).length;
  const left = c.rules.filter((r) => !r.settled && (r.status === "failed" || r.status === "stopped")).length;
  const accepted = c.rules.filter((r) => r.edit?.decision === "accepted").length;
  const shown = only ? c.rules.filter((r) => r.needsYou) : c.rules;
  const open = (p: ContractRule["places"][number]) =>
    setSource({
      kind: "file",
      passageId: p.passageId,
      title: c.fileName,
      citations: [],
      decided: "",
      paragraph: 0,
      page: p.page,
    });
  return (
    <div className="flex min-h-0 flex-1">
      <main className="min-w-0 flex-1 overflow-y-auto px-5 py-5 md:px-9">
        <div className="mx-auto max-w-[820px]">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0">
              <h2 className="m-0 text-lg font-semibold wrap-anywhere">{c.fileName}</h2>
              <p role="status" className="m-0 text-[13px] text-soft">
                {c.playbook} ·{" "}
                {c.working
                  ? `${done} of ${c.rules.length} rules checked`
                  : `${c.open === 0 ? "nothing left to decide" : `${c.open} to decide`}${accepted ? `, ${accepted === 1 ? "1 edit" : `${accepted} edits`} accepted` : ""}`}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[13px]">
              <label className="flex items-center gap-1.5 text-soft">
                <input
                  type="checkbox"
                  className="accent-act"
                  checked={only}
                  onChange={(e) => setOnly(e.target.checked)}
                />
                Only what needs you
              </label>
              <ExportButtons path={`/v1/contract-reviews/${reviewId}/export`} name={`${c.fileName} review`} />
              {edit && c.working && (
                <Button quiet disabled={stop.isPending || stop.isSuccess} onClick={() => stop.mutate()}>
                  Stop
                </Button>
              )}
              {edit && !c.working && left > 0 && (
                <Button disabled={again.isPending} onClick={() => again.mutate()}>
                  Check {left} again
                </Button>
              )}
            </div>
          </div>
          {edit && !c.working && accepted > 0 && <Copy matter={matter} review={c} accepted={accepted} />}
          {(stop.error ?? again.error) && <ErrorNote error={stop.error ?? again.error} />}
          {c.unread && (
            <p className="m-0 mt-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
              These pages could not be read: {c.unread}. A clause on them would not be found.
            </p>
          )}
          {shown.length === 0 && <p className="text-soft">Nothing needs you now.</p>}
          {shown.map((r) => (
            <RuleView key={r.id} rule={r} edit={edit} onSource={open} onChanged={settle} />
          ))}
        </div>
      </main>
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

const whyNot: Record<ContractCopy["notMade"][number]["reason"], string> = {
  not_found: "the words do not stand together in one paragraph of the file",
  repeated: "the words stand in more than one place",
  already_changed: "someone's tracked changes are in that paragraph already",
  overlaps: "it touches the same words as another edit",
  not_possible: "the words are in a place we cannot change, such as a link, a field or a header",
};
const noCopy: Record<Exclude<ContractCopy["outcome"], "made">, string> = {
  not_word: "This is not a Word file we can open.",
  unreadable: "The file is damaged or built in an unusual way, so no copy was made.",
  too_big: "The file is too big for this.",
  nothing: "None of the edits could be made, so there is no copy.",
};

/** The accepted edits as tracked changes, in a copy that is scanned like any upload. */
function Copy({ matter, review: c, accepted }: { matter: Matter; review: ContractReview; accepted: number }) {
  const cache = useQueryClient();
  const [id, setId] = useState(newId); // the same copy, however often it is sent
  const [comments, setComments] = useState(false);
  const make = useMutation({
    mutationFn: (copy: string) =>
      read(
        agents.POST("/v1/contract-reviews/{reviewId}/copy", {
          params: { path: { reviewId: c.id } },
          body: { id: copy, comments },
        }),
      ),
    onSuccess: () => {
      setId(newId());
      void cache.invalidateQueries({ queryKey: ["files", matter.id] });
    },
  });
  const got = make.data,
    made = got?.outcome === "made" ? make.variables : undefined;
  const files = useQuery<MatterFile[]>({
    queryKey: ["files", matter.id],
    enabled: !!made,
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/files", { params: { path: { matterId: matter.id } } }))).files,
    refetchInterval: (q) => {
      const f = q.state.data?.find((d) => d.id === made);
      return gone(q.state.error) || (f && (f.status === "ready" || f.status === "failed")) ? false : 1500;
    },
  });
  const file = files.data?.find((d) => d.id === made);
  if (!/\.docx$/i.test(c.fileName))
    return (
      <p className="m-0 mt-3 text-[13px] text-soft">
        Tracked changes need a Word file, and this is a PDF. Save the review as Word or Excel for a list of the edits.
      </p>
    );
  return (
    <section aria-label="Copy with tracked changes" className="mt-4 rounded border border-line px-4 py-3 text-[13px]">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Button disabled={make.isPending} onClick={() => make.mutate(id)}>
          {got ? "Make another copy" : "Make a copy with tracked changes"}
        </Button>
        <label className="flex items-center gap-1.5">
          <input
            type="checkbox"
            className="accent-act"
            checked={comments}
            onChange={(e) => setComments(e.target.checked)}
          />
          Add the reasons as comments
        </label>
      </div>
      <p className="m-0 mt-2 text-soft">
        {comments
          ? "Whoever gets the file can read the reasons, the other side too. Take the comments out before you send it."
          : `Made from ${accepted === 1 ? "the edit" : `the ${accepted} edits`} you accepted. The contract itself stays as it is.`}
      </p>
      {make.isPending && <Waiting>Making the copy…</Waiting>}
      {make.error && <ErrorNote error={make.error} />}
      {got && (
        <div role="status" className="mt-3 border-t border-line pt-3">
          {got.outcome !== "made" ? (
            <p className="m-0 text-warn">{noCopy[got.outcome]}</p>
          ) : (
            <>
              <p className="m-0 font-medium wrap-anywhere">{got.name}</p>
              <div className="mt-1.5">
                {file?.status === "ready" ? (
                  <SaveFile matterId={matter.id} id={file.id} name={file.name} label="Download" quiet={false} />
                ) : file?.status === "failed" ? (
                  <p className="m-0 text-warn">The copy could not be used. {file.problem}</p>
                ) : files.error ? (
                  <ErrorNote error={files.error} retry={() => void files.refetch()} />
                ) : (
                  <Waiting>The copy is being scanned…</Waiting>
                )}
              </div>
              {got.addedAfter && (
                <p className="m-0 mt-2">
                  New clauses were put after “{got.addedAfter}”. Check that they belong there, and their numbers.
                </p>
              )}
            </>
          )}
          {got.notMade.length > 0 && (
            <>
              <p className="m-0 mt-2 font-medium text-warn">
                {got.notMade.length === 1
                  ? "One edit could not be made. Do it by hand:"
                  : `${got.notMade.length} edits could not be made. Do them by hand:`}
              </p>
              <ul className="m-0 pl-5">
                {got.notMade.map((x, i) => (
                  <li key={i}>
                    {x.topic}: {whyNot[x.reason]}.
                  </li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
    </section>
  );
}

const said: Record<ContractRule["decisions"][number]["action"], string> = {
  accepted: "Edit accepted",
  changed: "Edit accepted with other words",
  rejected: "Edit rejected",
  reopened: "Edit opened again",
  settled: "Marked as dealt with",
  unsettled: "Opened again",
};

function RuleView({
  rule: r,
  edit,
  onSource,
  onChanged,
}: {
  rule: ContractRule;
  edit: boolean;
  onSource: (p: ContractRule["places"][number]) => void;
  onChanged: () => Promise<unknown>;
}) {
  const params = { path: { ruleId: r.id } };
  const [words, setWords] = useState<string>();
  const decide = useMutation({
    mutationFn: (body: { action: "accepted" | "changed" | "rejected" | "reopened"; text?: string }) =>
      read(agents.PUT("/v1/contract-rules/{ruleId}/edit", { params, body })),
    onSuccess: async () => {
      setWords(undefined);
      await onChanged();
    },
  });
  const settled = useMutation({
    mutationFn: (on: boolean) => read(agents.PUT("/v1/contract-rules/{ruleId}", { params, body: { settled: on } })),
    onSuccess: onChanged,
  });
  const e = r.edit,
    look = looks[r.status],
    waiting = decide.isPending || settled.isPending;
  const first = r.places.filter((p) => p.decides),
    places = first.length ? first : r.places,
    more = r.places.length - places.length;
  const place = (p: ContractRule["places"][number], i: number) => (
    <li key={i} className="py-1">
      <button
        type="button"
        onClick={() => onSource(p)}
        className="cursor-pointer border-0 bg-transparent p-0 text-left text-ink hover:underline"
      >
        “{p.quote}” <span className="text-soft">page {p.page}</span>
      </button>
    </li>
  );
  return (
    <section aria-label={r.topic} className="mt-5 border-t border-line pt-4">
      <div className="flex flex-wrap items-center gap-2">
        <h3 className="m-0 text-[15px] font-semibold">{r.topic}</h3>
        <Label look={look.look}>{r.withinFallback ? "Fits what we can accept" : look.text}</Label>
        {r.required && r.status === "missing" && <Label look="warn">Must be in the contract</Label>}
        {r.needsYou && <span className="text-[13px] text-warn">Needs you</span>}
        {r.settled && <span className="text-[13px] text-ok">Dealt with</span>}
      </div>
      {r.reason && <p className="m-0 mt-1">{r.reason}</p>}
      {r.note && <p className="m-0 mt-1 text-[13px] text-warn">{r.note}</p>}
      {places.length > 0 && (
        <ul className="m-0 mt-1 list-none border-l-2 border-line p-0 pl-3 text-[13px]">{places.map(place)}</ul>
      )}
      {more > 0 && (
        <details className="mt-1 text-[13px]">
          <summary className="cursor-pointer text-soft">
            {more === 1 ? "One more place" : `${more} more places`} on this
          </summary>
          <ul className="m-0 list-none p-0 pl-3">{r.places.filter((p) => !p.decides).map(place)}</ul>
        </details>
      )}
      {e && (
        <div role="group" aria-label={`Proposed edit for ${r.topic}`} className="mt-3 rounded border border-line p-3">
          <Eyebrow as="p">
            {e.decision === "accepted"
              ? "Edit accepted"
              : e.decision === "rejected"
                ? "Edit rejected"
                : "Proposed edit"}
          </Eyebrow>
          <p
            className={`m-0 mt-1 leading-relaxed whitespace-pre-line ${e.decision === "rejected" ? "opacity-60" : ""}`}
          >
            {e.old ? (
              <>
                <del className="rounded bg-gap-bg px-0.5 text-gap">
                  <span className="sr-only">Take out: </span>
                  {e.old}
                </del>{" "}
              </>
            ) : (
              <span className="block text-[13px] text-soft">A new paragraph:</span>
            )}
            <ins className="rounded bg-ok-bg px-0.5 text-ok">
              <span className="sr-only">Put in: </span>
              {e.own ?? e.new}
            </ins>
          </p>
          <p className="m-0 mt-1 text-[13px] text-soft">
            {e.own !== undefined
              ? "Written by a lawyer."
              : e.fromPlaybook
                ? "The firm's own wording, from the playbook."
                : "Written by the AI from the playbook. Read it before you accept."}
          </p>
          {edit &&
            (words !== undefined ? (
              <form
                className="mt-2"
                onSubmit={(x) => {
                  x.preventDefault();
                  decide.mutate({ action: "changed", text: words.trim() });
                }}
              >
                <textarea
                  aria-label="The new words"
                  autoFocus
                  rows={3}
                  maxLength={5000}
                  value={words}
                  onChange={(x) => setWords(x.target.value)}
                  className="block w-full rounded border border-line bg-page p-2 text-sm text-ink"
                />
                <div className="mt-2 flex gap-2">
                  <Button type="submit" disabled={!words.trim() || waiting}>
                    Accept with these words
                  </Button>
                  <Button quiet onClick={() => setWords(undefined)}>
                    Cancel
                  </Button>
                </div>
              </form>
            ) : (
              <div className="mt-2 flex flex-wrap gap-2">
                {e.decision === "open" ? (
                  <>
                    <Button disabled={waiting} onClick={() => decide.mutate({ action: "accepted" })}>
                      Accept
                    </Button>
                    <Button quiet onClick={() => setWords(e.new)}>
                      Change
                    </Button>
                    <Button quiet disabled={waiting} onClick={() => decide.mutate({ action: "rejected" })}>
                      Reject
                    </Button>
                  </>
                ) : (
                  <Button quiet disabled={waiting} onClick={() => decide.mutate({ action: "reopened" })}>
                    Undo
                  </Button>
                )}
              </div>
            ))}
        </div>
      )}
      {(decide.error ?? settled.error) && <ErrorNote error={decide.error ?? settled.error} />}
      <div className="mt-2 flex flex-wrap items-start gap-x-4 gap-y-1 text-[13px]">
        {edit &&
          !busy(r) &&
          (r.settled ? (
            <button
              type="button"
              disabled={waiting}
              onClick={() => settled.mutate(false)}
              className="cursor-pointer border-0 bg-transparent p-0 text-soft hover:underline"
            >
              Open it again
            </button>
          ) : (
            r.needsYou && (
              <button
                type="button"
                disabled={waiting}
                onClick={() => settled.mutate(true)}
                className="cursor-pointer border-0 bg-transparent p-0 text-soft hover:underline"
              >
                I have dealt with this
              </button>
            )
          ))}
        <details>
          <summary className="cursor-pointer text-soft">The playbook's rule</summary>
          <dl className="m-0 mt-1 grid gap-x-4 gap-y-1 md:grid-cols-[120px_1fr]">
            {(
              [
                ["We want", r.want],
                ["We can accept", r.fallback],
                ["We never accept", r.never],
                ["Wording to use", r.clause],
              ] as const
            )
              .filter(([, t]) => t)
              .map(([k, t]) => (
                <div key={k} className="contents">
                  <dt className="text-soft">{k}</dt>
                  <dd className="m-0">{t}</dd>
                </div>
              ))}
          </dl>
        </details>
        {r.decisions.length > 0 && (
          <details>
            <summary className="cursor-pointer text-soft">Decisions</summary>
            <ul className="m-0 mt-1 list-none p-0">
              {r.decisions.map((d) => (
                <li key={d.at}>
                  {said[d.action]} by {d.mine ? "you" : "a colleague"}, {day(d.at)}
                  {d.text && `: ${d.text}`}
                </li>
              ))}
            </ul>
          </details>
        )}
        {r.leftOut > 0 && (
          <span className="text-soft">
            {r.leftOut === 1 ? "One place was" : `${r.leftOut} places were`} left out: the words did not match the
            contract.
          </span>
        )}
      </div>
    </section>
  );
}
