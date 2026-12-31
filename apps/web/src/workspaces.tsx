import { ApiError, core, type Matter, read } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { useState } from "react";
import { MattersInTrash } from "./deletions";
import { takeAsked } from "./facts";
import { NewMatter, SeveralMatters } from "./matterform";
import { canEdit, recent, useClients, useMatters, useWaiting } from "./data";
import { kinds } from "./format";
import { Page } from "./shell";
import { AskBox, useAsk } from "./ask";
import { Button, Dot, Eyebrow, Field, Label, ErrorNote, Waiting } from "./ui";

const line =
  "flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side";

function MatterRow({ p }: { p: Matter }) {
  return (
    <li>
      <Link to="/matters/$matterId" params={{ matterId: p.id }} className={line}>
        <span>{p.name}</span>
        <span className="flex items-center gap-2">
          {p.status !== "active" && <Label>Closed</Label>}
          <Label>{kinds[p.kind]}</Label>
        </span>
      </Link>
    </li>
  );
}

/** Clients, each with its matters. */
export function Workspaces() {
  const clients = useClients();
  const matters = useMatters();
  const [adding, setAdding] = useState<"client" | "matter" | "several">();
  const error = clients.error ?? matters.error;
  return (
    <Page>
      <div className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="m-0 text-2xl font-semibold tracking-tight">Workspaces</h1>
        {!adding && (
          <div className="flex flex-wrap gap-2">
            <Button quiet onClick={() => setAdding("client")}>
              Add client
            </Button>
            <Button quiet onClick={() => setAdding("several")}>
              Several matters at once
            </Button>
            <Button onClick={() => setAdding("matter")}>New matter</Button>
          </div>
        )}
      </div>
      <p className="mt-1 mb-6 text-soft">Your clients and their matters.</p>
      {adding === "client" && <NewClient onDone={() => setAdding(undefined)} />}
      {adding === "matter" && <NewMatter onCancel={() => setAdding(undefined)} />}
      {adding === "several" && <SeveralMatters onCancel={() => setAdding(undefined)} />}
      <WaitingForYou matters={matters.data ?? []} />
      {error && (
        <ErrorNote
          error={error}
          retry={() => {
            void clients.refetch();
            void matters.refetch();
          }}
        />
      )}
      {!error && (clients.isPending || matters.isPending) && <Waiting>Loading your clients…</Waiting>}
      {clients.data?.length === 0 && !adding && <p className="text-soft">Add a client to start your first matter.</p>}
      <MattersInTrash />
      {matters.data &&
        clients.data?.map((c) => (
          <section key={c.id} className="mb-7">
            <h2 className="m-0 mb-2 text-[15px] font-semibold">
              <Link
                to="/clients/$clientId"
                params={{ clientId: c.id }}
                className="text-ink no-underline hover:underline"
              >
                {c.name}
              </Link>{" "}
              <span className="ml-1 text-[13px] font-normal text-soft">
                {c.matterCount} {c.matterCount === 1 ? "matter" : "matters"}
              </span>
            </h2>
            <ul className="m-0 list-none border-b border-line p-0">
              {matters.data
                .filter((p) => p.clientId === c.id)
                .map((p) => (
                  <MatterRow key={p.id} p={p} />
                ))}
            </ul>
          </section>
        ))}
    </Page>
  );
}

function WaitingForYou({ matters }: { matters: Matter[] }) {
  const plans = useWaiting();
  if (plans.error) return <ErrorNote error={plans.error} retry={() => void plans.refetch()} />;
  return (
    <section className="mb-8">
      <Eyebrow className="mb-2">Waiting for you</Eyebrow>
      {plans.data?.chronologyRuns.length || plans.data?.tasks.length ? (
        <ul className="m-0 list-none border-b border-line p-0">
          {plans.data.chronologyRuns.map((r) => (
            <li key={r.id}>
              <Link to="/matters/$matterId/dates" params={{ matterId: r.matterId }} className={line}>
                <span className="flex items-center gap-2.5">
                  <Dot>Waiting for you</Dot>Agree the plan: {r.title.toLowerCase()} from {r.files}{" "}
                  {r.files === 1 ? "file" : "files"}
                </span>
                <span className="text-[13px] text-soft">{matters.find((p) => p.id === r.matterId)?.name}</span>
              </Link>
            </li>
          ))}
          {plans.data.tasks.map((t) => (
            <li key={t.id}>
              <Link
                to="/matters/$matterId/threads/$threadId"
                params={{ matterId: t.matterId, threadId: t.threadId }}
                className={line}
              >
                <span className="flex min-w-0 items-center gap-2.5">
                  <Dot>Waiting for you</Dot>
                  <span className="truncate">{t.question}</span>
                </span>
                <span className="shrink-0 text-[13px] text-soft">{matters.find((p) => p.id === t.matterId)?.name}</span>
              </Link>
            </li>
          ))}
        </ul>
      ) : (
        <p className="m-0 text-soft">{plans.isPending ? "Checking…" : "Nothing needs your attention."}</p>
      )}
    </section>
  );
}

function NewClient({ onDone }: { onDone: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const [name, setName] = useState("");
  const add = useMutation({
    mutationFn: () => read(core.POST("/v1/clients", { body: { name } })),
    onSuccess: async (c) => {
      await cache.invalidateQueries({ queryKey: ["clients"] });
      onDone();
      await go({ to: "/clients/$clientId", params: { clientId: c.id } });
    },
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!add.isPending) add.mutate();
      }}
      className="mb-7 rounded border border-line p-4"
    >
      <Field
        label="Client name"
        value={name}
        onChange={(e) => setName(e.target.value)}
        required
        maxLength={200}
        autoFocus
      />
      {add.error && <ErrorNote error={add.error} />}
      <div className="mt-3 flex justify-end gap-2">
        <Button quiet onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={add.isPending || !name.trim()}>
          Add client
        </Button>
      </div>
    </form>
  );
}

export function ClientPage() {
  const { clientId } = useParams({ strict: false });
  const clients = useClients();
  const matters = useMatters();
  const [creating, setCreating] = useState(false);
  const client = clients.data?.find((c) => c.id === clientId);
  const error = clients.error ?? matters.error;
  if (error)
    return (
      <Page>
        <ErrorNote error={error} />
      </Page>
    );
  if (clients.isPending || matters.isPending)
    return (
      <Page>
        <Waiting>Opening the client…</Waiting>
      </Page>
    );
  if (!client)
    return (
      <Page>
        <ErrorNote error={new ApiError(404)} />
      </Page>
    );
  const mine = (matters.data ?? []).filter((p) => p.clientId === clientId);
  return (
    <Page>
      <p className="m-0 text-[13px] text-soft">
        <Link to="/" className="text-soft no-underline hover:underline">
          Workspaces
        </Link>{" "}
        /
      </p>
      <div className="mb-6 flex items-center justify-between gap-4">
        <h1 className="m-0 text-2xl font-semibold tracking-tight">{client.name}</h1>
        {!creating && <Button onClick={() => setCreating(true)}>Create matter</Button>}
      </div>
      {creating && <NewMatter client={client} onCancel={() => setCreating(false)} />}
      {mine.length === 0 && !creating && <p className="text-soft">Create the first matter for this client.</p>}
      {mine.length > 0 && (
        <ul className="m-0 list-none border-b border-line p-0">
          {mine.map((p) => (
            <MatterRow key={p.id} p={p} />
          ))}
        </ul>
      )}
      <p className="mt-4 text-[13px] text-soft">You see only the matters you can open.</p>
    </Page>
  );
}

/** What the address says when a new thread belongs to no matter. */
const noMatter = "none";

export function NewThread() {
  const { matter, with: second } = useSearch({ strict: false });
  const [first] = useState(takeAsked);
  const matters = useMatters();
  const go = useNavigate();
  const choices = recent(matters.data ?? [], matter, Infinity).filter(canEdit);
  // Someone without a matter can still ask about the law.
  const chosen = matter === noMatter ? undefined : (choices.find((p) => p.id === matter) ?? choices[0]);
  const ask = useAsk(
    chosen?.id,
    undefined,
    (threadId, matterId) =>
      void go(
        matterId
          ? { to: "/matters/$matterId/threads/$threadId", params: { matterId, threadId } }
          : { to: "/threads/$threadId", params: { threadId } },
      ),
  );
  return (
    <Page>
      <div className="mx-auto mt-[12vh] max-w-[680px]">
        <h1 className="mb-5 text-2xl font-semibold tracking-tight">New thread</h1>
        {matters.isPending && <Waiting>Loading your matters…</Waiting>}
        {matters.error && <ErrorNote error={matters.error} retry={() => void matters.refetch()} />}
        {matters.data && (
          <>
            <label className="mb-3 flex items-center gap-2 text-[13px] text-soft">
              Matter{" "}
              <select
                disabled={ask.isPending}
                value={chosen?.id ?? noMatter}
                onChange={(e) => void go({ to: "/new", search: { matter: e.target.value }, replace: true })}
                className="min-w-0 flex-1 truncate rounded border border-line bg-page px-2 py-1.5 text-ink"
              >
                {choices.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.clientName} / {p.name}
                  </option>
                ))}
                <option value={noMatter}>No matter: a question of law</option>
              </select>
            </label>
            {!chosen && (
              <p className="mt-0 mb-3 text-[13px] text-soft">
                It searches Supreme Court judgments, and reads no file of any matter. Only you can see this thread.
                Leave out names and details of a client: they belong in a matter.
              </p>
            )}
            <AskBox
              key={chosen?.id ?? noMatter}
              start={first}
              mayAdd
              startWith={second !== chosen?.id ? second : undefined}
              matter={chosen}
              law={!chosen}
              label={chosen ? `Ask about ${chosen.name}` : "Ask about the law"}
              busy={ask.isPending}
              error={ask.error}
              onAsk={(asked) => ask.mutateAsync(asked)}
            />
          </>
        )}
      </div>
    </Page>
  );
}
