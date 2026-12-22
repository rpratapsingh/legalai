import {
  agents,
  ApiError,
  type ContractForWord,
  type ContractReviewSummary,
  core,
  type EditForWord,
  type Matter,
  read,
} from "@legalai/api-client";
import { Button, Label, type Look, Mark, Waiting } from "@legalai/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { State } from "./place";
import { signIn, signOut } from "./signin";
import { canTrack, look, type Outcome, put, show } from "./word";

const status = (e: unknown) => (e instanceof ApiError ? e.status : 0);
const box = "mt-1 block w-full rounded border border-line bg-page px-2 py-2 text-sm text-ink";

function Trouble({ error, retry }: { error: unknown; retry?: () => void }) {
  const s = status(error);
  return (
    <div role="alert" className="my-3 rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
      {s === 404
        ? "This isn't here, or you don't have access to it."
        : s === 429
          ? "That was a lot at once. Wait a moment and try again."
          : "That didn't work. Check your connection and try again."}
      {retry && (
        <div className="mt-2">
          <Button quiet onClick={retry}>
            Try again
          </Button>
        </div>
      )}
    </div>
  );
}

export function Panel() {
  const cache = useQueryClient();
  const [on, setOn] = useState(false);
  const [ended, setEnded] = useState(false);
  const [matter, setMatter] = useState("");
  const [review, setReview] = useState("");
  const start = useMutation({
    mutationFn: signIn,
    onSuccess: () => {
      setEnded(false);
      setOn(true);
    },
  });
  const leave = async (over: boolean) => {
    await signOut();
    cache.clear();
    setOn(false);
    setEnded(over);
    setMatter("");
    setReview("");
  };
  // Any answer that says "nobody is signed in" ends it here, too.
  useEffect(
    () =>
      cache.getQueryCache().subscribe((e) => {
        if (e.type === "updated" && status(e.query.state.error) === 401) void leave(true);
      }),
    [cache],
  );
  if (!canTrack())
    return (
      <Frame>
        <p className="text-warn">
          This version of Word cannot take tracked changes from an add-in. You need version 2208 or newer, or Word on
          the web. In legalAI you can still make a copy with tracked changes.
        </p>
      </Frame>
    );
  if (!on)
    return (
      <Frame>
        <p className="mt-0 mb-3 text-soft">
          {ended
            ? "Your session ended. Sign in again."
            : "Put the edits you accepted in a contract review into this document, as tracked changes."}
        </p>
        <Button disabled={start.isPending} onClick={() => start.mutate()}>
          {start.isPending ? "Waiting for the sign-in window…" : "Sign in"}
        </Button>
        {start.error && (
          <p role="alert" className="text-[13px] text-warn">
            The sign-in window was closed or could not open. Try again.
          </p>
        )}
      </Frame>
    );
  return (
    <Frame onLeave={() => void leave(false)}>
      <Choose
        matter={matter}
        review={review}
        onMatter={(m) => {
          setMatter(m);
          setReview("");
        }}
        onReview={setReview}
      />
      {review && <Edits key={review} reviewId={review} onEnded={() => void leave(true)} />}
    </Frame>
  );
}

const Frame = ({ children, onLeave }: { children: React.ReactNode; onLeave?: () => void }) => (
  <main className="px-4 py-4 text-sm">
    <div className="mb-4 flex items-center justify-between">
      <h1 className="m-0 flex items-center gap-2 text-base font-semibold">
        <Mark />
        legalAI
      </h1>
      {onLeave && (
        <button
          type="button"
          onClick={onLeave}
          className="cursor-pointer border-0 bg-transparent p-0 text-[13px] text-soft hover:underline"
        >
          Sign out
        </button>
      )}
    </div>
    {children}
  </main>
);

const fileName = () => {
  const last = (Office.context.document.url ?? "").split(/[\\/]/).pop()?.split("?")[0] ?? "";
  try {
    return decodeURIComponent(last).toLowerCase();
  } catch {
    return last.toLowerCase(); // a name with a bare %, such as "Fee 100%.docx", is already plain
  }
};
const named = (r: ContractReviewSummary) => r.fileName.toLowerCase() === fileName();

function Choose({
  matter,
  review,
  onMatter,
  onReview,
}: {
  matter: string;
  review: string;
  onMatter: (id: string) => void;
  onReview: (id: string) => void;
}) {
  const matters = useQuery<Matter[]>({
    queryKey: ["matters"],
    queryFn: async () => (await read(core.GET("/v1/matters"))).matters,
  });
  const reviews = useQuery<ContractReviewSummary[]>({
    queryKey: ["reviews", matter],
    enabled: !!matter,
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/contract-reviews", { params: { path: { matterId: matter } } })))
        .reviews,
  });
  const list = [...(reviews.data ?? [])].sort((a, b) => Number(named(b)) - Number(named(a)));
  return (
    <div className="flex flex-col gap-3">
      <label className="text-[13px] text-soft">
        Matter
        <select value={matter} disabled={!matters.data} onChange={(e) => onMatter(e.target.value)} className={box}>
          <option value="">Choose…</option>
          {matters.data?.map((p) => (
            <option key={p.id} value={p.id}>
              {p.clientName}: {p.name}
            </option>
          ))}
        </select>
      </label>
      {matters.error && <Trouble error={matters.error} retry={() => void matters.refetch()} />}
      {matter && (
        <label className="text-[13px] text-soft">
          Contract review
          <select value={review} disabled={!list.length} onChange={(e) => onReview(e.target.value)} className={box}>
            <option value="">{reviews.data && !list.length ? "No contract was reviewed here" : "Choose…"}</option>
            {list.map((r) => (
              <option key={r.id} value={r.id}>
                {r.fileName}, {r.playbook}
                {named(r) ? " (this file's name)" : ""}
              </option>
            ))}
          </select>
        </label>
      )}
      {reviews.error && <Trouble error={reviews.error} retry={() => void reviews.refetch()} />}
    </div>
  );
}

const labels: Record<State, { text: string; look: Look }> = {
  open: { text: "Not in yet", look: "open" },
  in: { text: "In the document", look: "ok" },
  changed: { text: "Text has changed", look: "warn" },
  twice: { text: "Stands there twice", look: "warn" },
  overlaps: { text: "Overlaps another edit", look: "warn" },
  lines: { text: "Make it by hand", look: "warn" },
  problem: { text: "Make it by hand", look: "warn" },
};
const why: Partial<Record<State, string>> = {
  changed: "This paragraph is not in the document as it was reviewed. Someone changed it, or this is another document.",
  twice: "The same paragraph stands there more than once, so we cannot tell which one is meant.",
  overlaps: "Another edit has already changed these words.",
  lines: "The new wording has several paragraphs, which cannot replace words inside one.",
  problem: "The old words could not be found in one place of the reviewed file.",
};
const after: Record<Exclude<Outcome, "in">, string> = {
  not_open: "This edit was not made, because the paragraph has changed.",
  by_hand: "Word could not find the exact place, so nothing was changed. Make this edit by hand.",
  look: "The edit was made, but the document does not read as expected. Look at it, and use Undo if it is wrong.",
};

function Edits({ reviewId, onEnded }: { reviewId: string; onEnded: () => void }) {
  const cache = useQueryClient(),
    params = { path: { reviewId } };
  const review = useQuery<ContractForWord>({
    queryKey: ["review", reviewId],
    queryFn: () => read(agents.GET("/v1/contract-reviews/{reviewId}/word", { params })),
  });
  const edits = review.data?.edits ?? [];
  const placed = useQuery({
    queryKey: ["placed", reviewId, review.dataUpdatedAt],
    enabled: !!review.data && review.data.outcome === "found",
    queryFn: () => look(edits),
    refetchOnWindowFocus: true,
    staleTime: 0,
    gcTime: 0,
  });
  const [notes, setNotes] = useState<Record<string, string>>({});
  const ended = (e: unknown) => {
    if (status(e) === 401) onEnded();
  };
  const go = useMutation({
    // The activity log comes first. If it cannot be written, nothing is changed.
    mutationFn: async (ids: string[]) => {
      await read(agents.POST("/v1/contract-reviews/{reviewId}/word", { params }));
      return put(edits, ids);
    },
    onSuccess: (done) =>
      setNotes((n) => ({ ...n, ...Object.fromEntries([...done].map(([id, o]) => [id, o === "in" ? "" : after[o]])) })),
    onError: ended,
    onSettled: () => placed.refetch(),
  });
  const decide = useMutation({
    mutationFn: ({ id, action }: { id: string; action: "accepted" | "rejected" }) =>
      read(agents.PUT("/v1/contract-rules/{ruleId}/edit", { params: { path: { ruleId: id } }, body: { action } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["review", reviewId] }),
    onError: ended,
  });
  if (review.isPending) return <Waiting>Reading the review…</Waiting>;
  if (review.error) return <Trouble error={review.error} retry={() => void review.refetch()} />;
  if (review.data.outcome !== "found")
    return (
      <p className="text-warn">
        {review.data.outcome === "not_word"
          ? "This contract was reviewed as a PDF, so its edits have no place in a Word document."
          : "The reviewed file cannot be opened, so its edits have no place."}
      </p>
    );
  if (placed.error) return <Trouble error={placed.error} retry={() => void placed.refetch()} />;
  if (!placed.data) return <Waiting>Comparing with this document…</Waiting>;
  const state = (e: EditForWord) => placed.data.get(e.ruleId)?.state ?? "changed";
  const ready = edits.filter((e) => e.decision === "accepted" && state(e) === "open"),
    working = go.isPending || decide.isPending;
  const strange = edits.length > 0 && edits.every((e) => state(e) === "changed" || state(e) === "problem");
  return (
    <section aria-label="Edits" className="mt-4">
      {edits.length === 0 && <p className="text-soft">This review proposes no edits.</p>}
      {strange && (
        <p role="alert" className="rounded bg-warn-bg px-3 py-2 text-[13px] text-warn">
          None of these edits fits here. Is this the contract “{review.data.fileName}”?
        </p>
      )}
      {edits.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Button disabled={!ready.length || working} onClick={() => go.mutate(ready.map((e) => e.ruleId))}>
            {go.isPending
              ? "Putting them in…"
              : ready.length === 0
                ? "Nothing to put in"
                : ready.length === 1
                  ? "Put in the accepted edit"
                  : `Put in ${ready.length} accepted edits`}
          </Button>
          <Button
            quiet
            disabled={working || placed.isFetching}
            onClick={() => {
              void review.refetch();
              void placed.refetch();
            }}
          >
            Check again
          </Button>
        </div>
      )}
      {!!go.error && status(go.error) !== 401 && (
        <p role="alert" className="text-[13px] text-warn">
          That stopped before it was finished. Check the document; what is in is marked below.
        </p>
      )}
      {!!decide.error && status(decide.error) !== 401 && <Trouble error={decide.error} />}
      <ul className="m-0 list-none p-0">
        {edits.map((e) => {
          const s = state(e),
            l = e.decision === "open" && s === "open" ? { text: "To decide", look: "warn" as const } : labels[s],
            note = notes[e.ruleId] || why[s];
          return (
            <li key={e.ruleId} aria-label={e.topic} className="border-t border-line py-3">
              <div className="flex items-center justify-between gap-2">
                <h2 className="m-0 text-sm font-semibold">{e.topic}</h2>
                <Label look={l.look}>{l.text}</Label>
              </div>
              {e.reason && <p className="m-0 mt-1 text-[13px]">{e.reason}</p>}
              <p className="m-0 mt-2 leading-relaxed whitespace-pre-line">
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
                  {e.new}
                </ins>
              </p>
              {e.decision === "open" && (
                <p className="m-0 mt-1 text-[13px] text-soft">
                  {e.fromPlaybook
                    ? "The firm's own wording, from the playbook."
                    : "Written by the AI from the playbook. Read it before you accept."}
                </p>
              )}
              {!e.old && s === "open" && (
                <p className="m-0 mt-1 text-[13px] text-soft">
                  It goes after the last numbered clause. Check its place and its number.
                </p>
              )}
              {note && s !== "in" && <p className="m-0 mt-1 text-[13px] text-warn">{note}</p>}
              <div className="mt-2 flex flex-wrap gap-2">
                {e.decision === "open" && review.data.canEdit && s !== "in" && (
                  <>
                    <Button
                      disabled={working}
                      aria-label={`Accept the edit for ${e.topic}`}
                      onClick={() => decide.mutate({ id: e.ruleId, action: "accepted" })}
                    >
                      Accept
                    </Button>
                    <Button
                      quiet
                      disabled={working}
                      aria-label={`Reject the edit for ${e.topic}`}
                      onClick={() => decide.mutate({ id: e.ruleId, action: "rejected" })}
                    >
                      Reject
                    </Button>
                  </>
                )}
                {e.decision === "accepted" && s === "open" && (
                  <Button
                    disabled={working}
                    aria-label={`Put in the edit for ${e.topic}`}
                    onClick={() => go.mutate([e.ruleId])}
                  >
                    Put it in
                  </Button>
                )}
                {(placed.data.get(e.ruleId)?.at ?? -1) >= 0 && (
                  <Button
                    quiet
                    disabled={working}
                    aria-label={`Show the place for ${e.topic}`}
                    onClick={() => void show(edits, e.ruleId)}
                  >
                    Show the place
                  </Button>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </section>
  );
}
