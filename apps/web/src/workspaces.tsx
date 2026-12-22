import { ApiError, type Client, core, type Kind, type Project, read } from "@legalai/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { type FormEvent, useState } from "react";
import { MattersInTrash } from "./deletions";
import { canEdit, recent, useClients, useProjects, useWaiting } from "./data";
import { kinds } from "./format";
import { Page } from "./shell";
import { AskBox, useAsk } from "./thread";
import { Button, Dot, Eyebrow, Field, Label, Problem, Waiting } from "./ui";

const line =
  "flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side";

function MatterRow({ p }: { p: Project }) {
  return (
    <li>
      <Link to="/projects/$projectId" params={{ projectId: p.id }} className={line}>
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
  const projects = useProjects();
  const [adding, setAdding] = useState(false);
  const error = clients.error ?? projects.error;
  return (
    <Page>
      <div className="flex items-center justify-between gap-4">
        <h1 className="m-0 text-2xl font-semibold tracking-tight">Workspaces</h1>
        {!adding && <Button onClick={() => setAdding(true)}>Add client</Button>}
      </div>
      <p className="mt-1 mb-6 text-soft">Your clients and their matters.</p>
      {adding && <NewClient onDone={() => setAdding(false)} />}
      <WaitingForYou projects={projects.data ?? []} />
      {error && (
        <Problem
          error={error}
          retry={() => {
            void clients.refetch();
            void projects.refetch();
          }}
        />
      )}
      {!error && (clients.isPending || projects.isPending) && <Waiting>Loading your clients…</Waiting>}
      {clients.data?.length === 0 && !adding && <p className="text-soft">Add a client to start your first matter.</p>}
      <MattersInTrash />
      {projects.data &&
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
                {c.projectCount} {c.projectCount === 1 ? "matter" : "matters"}
              </span>
            </h2>
            <ul className="m-0 list-none border-b border-line p-0">
              {projects.data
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

function WaitingForYou({ projects }: { projects: Project[] }) {
  const plans = useWaiting();
  if (plans.error) return <Problem error={plans.error} retry={() => void plans.refetch()} />;
  return (
    <section className="mb-8">
      <Eyebrow className="mb-2">Waiting for you</Eyebrow>
      {plans.data?.runs.length || plans.data?.tasks.length ? (
        <ul className="m-0 list-none border-b border-line p-0">
          {plans.data.runs.map((r) => (
            <li key={r.id}>
              <Link to="/projects/$projectId/dates" params={{ projectId: r.projectId }} className={line}>
                <span className="flex items-center gap-2.5">
                  <Dot>Waiting for you</Dot>Agree the plan: {r.title.toLowerCase()} from {r.files}{" "}
                  {r.files === 1 ? "document" : "documents"}
                </span>
                <span className="text-[13px] text-soft">{projects.find((p) => p.id === r.projectId)?.name}</span>
              </Link>
            </li>
          ))}
          {plans.data.tasks.map((t) => (
            <li key={t.id}>
              <Link
                to="/projects/$projectId/threads/$threadId"
                params={{ projectId: t.projectId, threadId: t.threadId }}
                className={line}
              >
                <span className="flex min-w-0 items-center gap-2.5">
                  <Dot>Waiting for you</Dot>
                  <span className="truncate">{t.question}</span>
                </span>
                <span className="shrink-0 text-[13px] text-soft">
                  {projects.find((p) => p.id === t.projectId)?.name}
                </span>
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
      {add.error && <Problem error={add.error} />}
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
  const projects = useProjects();
  const [creating, setCreating] = useState(false);
  const client = clients.data?.find((c) => c.id === clientId);
  const error = clients.error ?? projects.error;
  if (error)
    return (
      <Page>
        <Problem error={error} />
      </Page>
    );
  if (clients.isPending || projects.isPending)
    return (
      <Page>
        <Waiting>Opening the client…</Waiting>
      </Page>
    );
  if (!client)
    return (
      <Page>
        <Problem error={new ApiError(404)} />
      </Page>
    );
  const mine = (projects.data ?? []).filter((p) => p.clientId === clientId);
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

function NewMatter({ client, onCancel }: { client: Client; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const [kind, setKind] = useState<Kind>("litigation");
  const [made, setMade] = useState<string>();
  const open = (projectId: string) => go({ to: "/projects/$projectId", params: { projectId } });
  const create = useMutation({
    mutationFn: (f: FormData) => {
      const v = (n: string) => String(f.get(n) ?? "");
      return read(
        core.POST("/v1/projects", {
          body: {
            clientId: client.id,
            kind,
            name: v("name"),
            opposingParty: v("opposing"),
            court: v("court"),
            caseNumber: v("number"),
          },
        }),
      );
    },
    onSuccess: async (r) => {
      await Promise.all([
        cache.invalidateQueries({ queryKey: ["projects"] }),
        cache.invalidateQueries({ queryKey: ["clients"] }),
      ]);
      if (r.possibleConflict) setMade(r.id);
      else await open(r.id);
    },
  });
  if (made)
    return (
      <div role="alert" className="mb-6 rounded bg-warn-bg p-4 text-warn">
        <p className="m-0 font-medium">Possible conflict with an existing client</p>
        <p className="my-2 text-[13px]">
          The matter was created and this was recorded. Ask your conflicts team before you add files.
        </p>
        <Button quiet onClick={() => void open(made)}>
          Open matter
        </Button>
      </div>
    );
  return (
    <form
      onSubmit={(e: FormEvent<HTMLFormElement>) => {
        e.preventDefault();
        if (!create.isPending) create.mutate(new FormData(e.currentTarget));
      }}
      className="mb-6 grid grid-cols-2 gap-4 rounded border border-line p-4"
    >
      <fieldset className="col-span-2 m-0 border-0 p-0">
        <legend className="mb-1 p-0 text-[13px] text-soft">Type</legend>
        <div className="flex flex-wrap gap-2">
          {(Object.keys(kinds) as Kind[]).map((k) => (
            <label
              key={k}
              className={`cursor-pointer rounded border px-3 py-1.5 text-[13px] has-focus-visible:outline-2 ${k === kind ? "border-act font-medium" : "border-line text-soft"}`}
            >
              <input type="radio" name="kind" className="sr-only" checked={k === kind} onChange={() => setKind(k)} />
              {kinds[k]}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="col-span-2">
        <Field label="Matter name" name="name" required maxLength={200} autoFocus />
      </div>
      <Field label="Opposing party (optional)" name="opposing" maxLength={200} />
      <Field label="Court (optional)" name="court" maxLength={200} />
      <Field label="Case number (optional)" name="number" maxLength={100} />
      <p className="col-span-2 m-0 text-[13px] text-soft">Only you can see the matter until people are added to it.</p>
      {create.error && (
        <div className="col-span-2">
          <Problem error={create.error} />
        </div>
      )}
      <div className="col-span-2 flex justify-end gap-2">
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" disabled={create.isPending}>
          Create matter
        </Button>
      </div>
    </form>
  );
}

/** A thread always belongs to a matter, so the matter is chosen first. */
export function NewThread() {
  const { matter } = useSearch({ strict: false });
  const projects = useProjects();
  const go = useNavigate();
  const choices = recent(projects.data ?? [], matter, Infinity).filter(canEdit);
  const chosen = choices.find((p) => p.id === matter) ?? choices[0];
  const ask = useAsk(
    chosen?.id ?? "",
    undefined,
    (threadId) =>
      void go({ to: "/projects/$projectId/threads/$threadId", params: { projectId: chosen!.id, threadId } }),
  );
  return (
    <Page>
      <div className="mx-auto mt-[12vh] max-w-[680px]">
        <h1 className="mb-5 text-2xl font-semibold tracking-tight">New thread</h1>
        {projects.isPending && <Waiting>Loading your matters…</Waiting>}
        {projects.error && <Problem error={projects.error} retry={() => void projects.refetch()} />}
        {projects.data && !chosen && (
          <p className="text-soft">
            You have no matter to ask in yet.{" "}
            <Link to="/" className="text-ink">
              Open Workspaces
            </Link>{" "}
            to create one.
          </p>
        )}
        {chosen && (
          <>
            <label className="mb-3 flex items-center gap-2 text-[13px] text-soft">
              Matter{" "}
              <select
                value={chosen.id}
                onChange={(e) => void go({ to: "/new", search: { matter: e.target.value }, replace: true })}
                className="min-w-0 flex-1 truncate rounded border border-line bg-page px-2 py-1.5 text-ink"
              >
                {choices.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.clientName} / {p.name}
                  </option>
                ))}
              </select>
            </label>
            <AskBox
              key={chosen.id}
              project={chosen}
              label={`Ask about ${chosen.name}`}
              busy={ask.isPending}
              error={ask.error}
              onAsk={(text, lookIn, work) => ask.mutateAsync({ text, lookIn, work })}
            />
          </>
        )}
      </div>
    </Page>
  );
}
