import {
  type ListedThread,
  read,
  research,
  type Question,
  type Source,
  type Task,
  type Thread,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";
import { HowItGotThere } from "./answer";
import { AskBox, sameAs, useAsk } from "./ask";
import { gone, useMyThreads } from "./data";
import { day } from "./format";
import { MatterOf, ThreadLink } from "./search";
import { Page } from "./shell";
import { Chosen, count } from "./sources";
import { QuestionBlock, SourcePanel } from "./thread";
import { view } from "./useTask";
import { AskNext } from "./answer";
import { Button, Eyebrow, ErrorNote, Panel, Star, Waiting } from "./ui";

/** Pins a thread for this person only. */
export function PinButton({ threadId, title, pinned }: { threadId: string; title: string; pinned: boolean }) {
  const cache = useQueryClient();
  const pin = useMutation({
    mutationFn: (): Promise<unknown> => {
      const at = { params: { path: { threadId } } };
      return pinned
        ? read(research.DELETE("/v1/threads/{threadId}/pin", at))
        : read(research.PUT("/v1/threads/{threadId}/pin", at));
    },
    onSettled: () =>
      Promise.all([
        cache.invalidateQueries({ queryKey: ["my-threads"] }),
        cache.invalidateQueries({ queryKey: ["thread", threadId] }),
      ]),
  });
  return (
    <button
      type="button"
      aria-pressed={pinned}
      aria-label={`Pin “${title}”`}
      title={pin.error ? "That didn't work. Try again." : pinned ? "Unpin" : "Pin"}
      disabled={pin.isPending}
      onClick={() => pin.mutate()}
      className={`shrink-0 cursor-pointer rounded border-0 bg-transparent p-1.5 hover:bg-side ${pin.error ? "text-warn" : pinned ? "text-ink" : "text-soft"}`}
    >
      <Star size={15} aria-hidden fill={pinned ? "currentColor" : "none"} />
    </button>
  );
}

/** Every thread this person asked in, and those they pinned. */
export function MyThreads() {
  const all = useMyThreads();
  const [name, setName] = useState("");
  const shown = (all.data ?? []).filter((t) => t.title.toLowerCase().includes(name.trim().toLowerCase()));
  const pinned = shown.filter((t) => t.pinned),
    rest = shown.filter((t) => !t.pinned);
  return (
    <Page>
      <h1 className="m-0 text-2xl font-semibold tracking-tight">My threads</h1>
      <p className="mt-1 mb-5 text-soft">
        Threads you asked in, in any matter. The star keeps one at the top, for you only.
      </p>
      {all.isPending && <Waiting>Loading your threads…</Waiting>}
      {all.error && <ErrorNote error={all.error} retry={() => void all.refetch()} />}
      {all.data?.length === 0 && <p className="text-soft">Your questions and their answers will be listed here.</p>}
      {(all.data?.length ?? 0) > 8 && (
        <label className="mb-5 block text-[13px] text-soft">
          Find by title
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="mt-1 block w-full max-w-sm rounded border border-line bg-page px-3 py-2 text-sm text-ink"
          />
        </label>
      )}
      {!!all.data?.length && shown.length === 0 && <p className="text-soft">No thread has these words in its title.</p>}
      {pinned.length > 0 && (
        <>
          <Eyebrow className="mb-2">Pinned</Eyebrow>
          <List all={pinned} />
        </>
      )}
      {rest.length > 0 && (
        <>
          {pinned.length > 0 && <Eyebrow className="mt-7 mb-2">The rest</Eyebrow>}
          <List all={rest} />
        </>
      )}
    </Page>
  );
}

const List = ({ all }: { all: ListedThread[] }) => (
  <ul className="m-0 list-none border-b border-line p-0">
    {all.map((t) => (
      <li key={t.id} className="flex items-center gap-1 border-t border-line hover:bg-side">
        <PinButton threadId={t.id} title={t.title} pinned={t.pinned} />
        <ThreadLink
          thread={t}
          className="flex min-w-0 flex-1 items-center justify-between gap-4 py-2.5 pr-2 text-ink no-underline"
        >
          <span className="min-w-0">
            <span className="block truncate">{t.title}</span>
            <span className="text-[13px]">
              <MatterOf thread={t} />
            </span>
          </span>
          <span className="shrink-0 text-[13px] text-soft">{day(t.at)}</span>
        </ThreadLink>
      </li>
    ))}
  </ul>
);

export type Asking = { at: string; q?: Question; task?: Task };

/** What each question of a thread read: where it looked, what was chosen for it, and
 *  every source it was given. */
export function ThreadDetails({
  asked,
  matterId,
  onSource,
  onClose,
}: {
  asked: Asking[];
  matterId?: string;
  onSource: (s: Source) => void;
  onClose: () => void;
}) {
  return (
    <Panel
      label="Thread details"
      onClose={onClose}
      title={<h2 className="m-0 text-[15px] font-semibold">Thread details</h2>}
      top={<p className="m-0 mt-1 text-[13px] text-soft">What each question read.</p>}
    >
      <ol className="m-0 list-none p-0">
        {asked.map(({ q, task, at }) => (
          <li key={(q ?? task)!.id} className="border-b border-line py-3 text-[13px] last:border-b-0">
            <p className="m-0 line-clamp-3 text-sm font-medium wrap-anywhere">{(q ?? task)!.text}</p>
            <p className="m-0 mb-1 text-soft">{day(at)}</p>
            {matterId && <Chosen matterId={matterId} of={(q ?? task)!} plain />}
            {q && (q.sourcesRead.length > 0 ? <HowItGotThere q={q} onSource={onSource} /> : <NothingRead q={q} />)}
            {task && <StepsOf task={task} />}
          </li>
        ))}
      </ol>
    </Panel>
  );
}

const NothingRead = ({ q }: { q: Question }) => (
  <p className="m-0 text-soft">
    {q.status === "running" ? "Still working. What it read is shown when it ends." : "It read no source."}
  </p>
);

function StepsOf({ task }: { task: Task }) {
  const steps = view(task.events).items.flatMap((x) => (x.kind === "step" ? [x.step] : []));
  if (steps.length === 0) return <p className="m-0 text-soft">It took no step.</p>;
  return (
    <details>
      <summary className="cursor-pointer text-soft hover:text-ink">{count(steps.length, "step")}</summary>
      <ol className="m-0 mt-2 grid gap-1 pl-5 text-soft">
        {steps.map((s) => (
          <li key={s.id} className="wrap-anywhere">
            {s.status === "running" ? s.now : s.done}
            {s.status === "failed" && " (failed)"}
            {!!s.found && `, ${count(s.found, "passage")}`}
          </li>
        ))}
      </ol>
    </details>
  );
}

/** A thread without a matter: questions of law only, seen by their author alone. */
export function LawThread() {
  const threadId = useParams({ strict: false }).threadId ?? "";
  return <LawThreadView key={threadId} threadId={threadId} />;
}

function LawThreadView({ threadId }: { threadId: string }) {
  const cache = useQueryClient();
  const go = useNavigate();
  const [source, setSource] = useState<Source>();
  const [details, setDetails] = useState(false);
  const [sure, setSure] = useState(false);
  const [added, setAdded] = useState<{ n: number; text: string }>();
  const thread = useQuery<Thread>({
    queryKey: ["thread", threadId],
    queryFn: () => read(research.GET("/v1/threads/{threadId}", { params: { path: { threadId } } })),
  });
  const ask = useAsk(undefined, threadId, () => undefined);
  const refresh = () => void cache.invalidateQueries({ queryKey: ["thread", threadId] });
  const stop = useMutation({
    mutationFn: (questionId: string) =>
      read(research.POST("/v1/questions/{questionId}/stop", { params: { path: { questionId } } })),
    onSuccess: refresh,
  });
  const remove = useMutation({
    mutationFn: () => read(research.DELETE("/v1/threads/{threadId}", { params: { path: { threadId } } })),
    onSuccess: async () => {
      await go({ to: "/threads" });
      cache.removeQueries({ queryKey: ["thread", threadId] });
      return cache.invalidateQueries({ queryKey: ["my-threads"] });
    },
  });
  const all = thread.data?.questions ?? [];
  const running = all.some((q) => q.status === "running");
  // A failed look for news keeps the page, and with it a half-written question.
  if (!thread.data || gone(thread.error))
    return (
      <Page>
        {thread.error ? (
          <ErrorNote error={thread.error} retry={() => void thread.refetch()} />
        ) : (
          <Waiting>Opening the thread…</Waiting>
        )}
      </Page>
    );
  // This page says that nobody else can see the thread, so it never shows a matter's.
  const matterId = thread.data.matterId;
  if (matterId) return <Navigate to="/matters/$matterId/threads/$threadId" params={{ matterId, threadId }} replace />;
  return (
    <div className="flex min-h-0 flex-1">
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center justify-between gap-3 border-b border-line px-5 py-3 md:px-8">
          <div className="min-w-0">
            <h1 className="m-0 truncate text-sm font-semibold">{thread.data.title}</h1>
            <p className="m-0 text-xs text-soft">No matter. Questions of law only. Nobody else can see this thread.</p>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            <PinButton threadId={threadId} title={thread.data.title} pinned={thread.data.pinned} />
            <Button quiet aria-expanded={details} onClick={() => setDetails(!details)}>
              Details
            </Button>
            <Button quiet onClick={() => setSure(true)}>
              Delete
            </Button>
          </div>
        </header>
        <div className="flex-1 overflow-y-auto px-5 py-6 md:px-8">
          <div className="mx-auto max-w-[760px]">
            {sure && (
              <div role="alert" className="mb-5 rounded border border-line bg-side p-3 text-[13px]">
                <p className="m-0 mb-2">Delete this thread and its answers? This can't be undone.</p>
                <div className="flex gap-2">
                  <Button disabled={remove.isPending} onClick={() => remove.mutate()}>
                    Delete for good
                  </Button>
                  <Button quiet onClick={() => setSure(false)}>
                    Keep it
                  </Button>
                </div>
              </div>
            )}
            {thread.error && <ErrorNote error={thread.error} retry={() => void thread.refetch()} />}
            {(remove.error ?? stop.error) && <ErrorNote error={remove.error ?? stop.error} />}
            {all.map((q) => (
              <QuestionBlock
                key={q.id}
                question={q}
                onSource={setSource}
                onEnd={refresh}
                onStop={() => stop.mutate(q.id)}
                onConfirm={() => ask.mutate({ ...sameAs(q), text: q.text, confirmed: true })}
                onPick={(text) => setAdded((was) => ({ n: (was?.n ?? 0) + 1, text }))}
                next={
                  q.status === "answered" && q === all.at(-1) ? (
                    <AskNext
                      all={q.askNext}
                      busy={ask.isPending}
                      onAsk={(text) => ask.mutate({ ...sameAs(q), skillId: undefined, text })}
                    />
                  ) : null
                }
              />
            ))}
          </div>
        </div>
        <div className="px-5 pb-5 md:px-8">
          <div className="mx-auto max-w-[760px]">
            <AskBox
              law
              add={added}
              label="Reply in this thread"
              busy={ask.isPending || running}
              error={ask.error}
              onAsk={(asked) => ask.mutateAsync(asked).then(() => setAdded(undefined))}
            />
          </div>
        </div>
      </div>
      {source ? (
        <SourcePanel source={source} onClose={() => setSource(undefined)} />
      ) : (
        details && (
          <ThreadDetails
            asked={all.map((q) => ({ at: q.askedAt, q }))}
            onSource={setSource}
            onClose={() => setDetails(false)}
          />
        )
      )}
    </div>
  );
}
