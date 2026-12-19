import { agents, ApiError, type Client, core, type Kind, type Me, type Project, read, research, type Run, type ThreadSummary } from "@legalai/api-client";
import { QueryCache, QueryClient, QueryClientProvider, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, Link, Outlet, RouterProvider, useNavigate, useParams } from "@tanstack/react-router";
import { type FormEvent, StrictMode, useState } from "react";
import { createRoot } from "react-dom/client";
import { Dates, Findings } from "./chronology";
import { Documents } from "./documents";
import { day, kinds } from "./format";
import "./styles.css";
import { AskBox, projectQuery, ThreadView, useAsk } from "./thread";
import { Button, Field, Label, Problem, Waiting } from "./ui";

const queries = new QueryClient({
  // A session that has ended takes the person back to sign-in, wherever they are.
  queryCache: new QueryCache({ onError: (e, q) => { if (e instanceof ApiError && e.status === 401 && q.queryKey[0] !== "me") void queries.invalidateQueries({ queryKey: ["me"] }); } }),
  defaultOptions: { queries: { retry: (n, e) => n < 2 && !(e instanceof ApiError && e.status < 500) } },
});

const useMe = () => useQuery<Me>({ queryKey: ["me"], queryFn: () => read(core.GET("/v1/me")) });
const useClients = () => useQuery<Client[]>({ queryKey: ["clients"], queryFn: async () => (await read(core.GET("/v1/clients"))).clients });
const useProjects = () => useQuery<Project[]>({ queryKey: ["projects"], queryFn: async () => (await read(core.GET("/v1/projects"))).projects });
const useThreads = (projectId: string) => useQuery<ThreadSummary[]>({ queryKey: ["threads", projectId], queryFn: async () => (await read(research.GET("/v1/projects/{projectId}/threads", { params: { path: { projectId } } }))).threads });

const item = "block truncate rounded-md px-2 py-1 text-sm text-ink no-underline hover:bg-line";
const here = { className: "bg-line font-medium" };

function ThreadLinks({ projectId }: { projectId: string }) {
  const threads = useThreads(projectId);
  return <ul className="list-none p-0 pl-4">{threads.data?.map((t) => <li key={t.id}><Link to="/projects/$projectId/threads/$threadId" params={{ projectId, threadId: t.id }} className={`${item} text-soft`} activeProps={here}>{t.title}</Link></li>)}</ul>;
}

function Shell() {
  const me = useMe();
  const signedIn = me.isSuccess;
  if (me.isPending) return <main className="p-10"><Waiting>Opening legalAI…</Waiting></main>;
  if (me.error instanceof ApiError && me.error.status === 401) {
    return <main className="mx-auto mt-32 max-w-sm p-6"><h1 className="text-2xl font-semibold">legalAI</h1><p className="mb-6 mt-2 text-soft">Legal research and case work, with every source checked.</p><a href="/api/core/v1/auth/login" className="inline-block rounded-md bg-act px-4 py-2 text-sm font-medium text-on-act no-underline">Sign in with your firm account</a></main>;
  }
  if (!signedIn) return <main className="p-10"><Problem error={me.error} retry={() => void me.refetch()} /></main>;
  return <div className="flex h-screen"><Sidebar me={me.data} /><div className="flex min-w-0 flex-1 flex-col"><Outlet /></div></div>;
}

function Sidebar({ me }: { me: Me }) {
  const clients = useClients();
  const projects = useProjects();
  const { projectId, clientId } = useParams({ strict: false });
  const out = useMutation({ mutationFn: () => read(core.POST("/v1/auth/logout" as never)), onSuccess: () => { queries.clear(); window.location.assign("/"); } });
  const openClient = clientId ?? projects.data?.find((p) => p.id === projectId)?.clientId;
  return (
    <nav aria-label="Main" className="flex w-[260px] shrink-0 flex-col overflow-y-auto border-r border-line bg-side p-3">
      <p className="m-0 px-2 py-2 text-lg font-semibold">legalAI</p>
      <Link to="/" className={item} activeProps={here} activeOptions={{ exact: true }}>Home</Link>
      <p className="mb-1 mt-5 px-2 text-xs text-soft">Clients</p>
      <ul className="m-0 list-none p-0">{clients.data?.map((c) => (
        <li key={c.id}>
          <Link to="/clients/$clientId" params={{ clientId: c.id }} className={item} activeProps={here}>{c.name}</Link>
          {c.id === openClient && <ul className="list-none p-0 pl-4">{projects.data?.filter((p) => p.clientId === c.id).map((p) => <li key={p.id}><Link to="/projects/$projectId" params={{ projectId: p.id }} className={item} activeProps={here} activeOptions={{ exact: true }}>{p.name}</Link>{p.id === projectId && <ThreadLinks projectId={p.id} />}</li>)}</ul>}
        </li>
      ))}</ul>
      <div className="mt-auto border-t border-line px-2 pt-3 text-sm"><p className="m-0 truncate">{me.email}</p><p className="m-0 mb-2 truncate text-soft">{me.firm}</p><Button quiet onClick={() => out.mutate()}>Sign out</Button></div>
    </nav>
  );
}

const Page = ({ children }: { children: React.ReactNode }) => <main className="flex-1 overflow-y-auto px-10 py-8"><div className="mx-auto max-w-[860px]">{children}</div></main>;

function ProjectRow({ p }: { p: Project }) {
  return <li className="border-t border-line"><Link to="/projects/$projectId" params={{ projectId: p.id }} className="flex items-center justify-between gap-4 px-1 py-2.5 text-ink no-underline hover:bg-side"><span>{p.name}</span><span className="text-sm text-soft">{kinds[p.kind]}{p.status !== "active" && " · closed"}</span></Link></li>;
}

function Home() {
  const clients = useClients();
  const projects = useProjects();
  const [adding, setAdding] = useState(false);
  const error = clients.error ?? projects.error;
  return (
    <Page>
      <section className="mb-8"><h1 className="mb-1 text-xl font-semibold">Waiting for you</h1><WaitingForYou projects={projects.data ?? []} /></section>
      <div className="flex items-center justify-between"><h2 className="m-0 text-xl font-semibold">Your clients and projects</h2>{!adding && <Button onClick={() => setAdding(true)}>Add client</Button>}</div>
      {adding && <NewClient onDone={() => setAdding(false)} />}
      {error && <Problem error={error} retry={() => { void clients.refetch(); void projects.refetch(); }} />}
      {(clients.isPending || projects.isPending) && <Waiting>Loading your clients…</Waiting>}
      {clients.data?.length === 0 && !adding && <p className="py-4 text-soft">Add a client to start your first project.</p>}
      {projects.data && clients.data?.map((c) => (
        <section key={c.id} className="mt-5">
          <h3 className="mb-1 text-[15px] font-medium"><Link to="/clients/$clientId" params={{ clientId: c.id }} className="text-ink no-underline hover:underline">{c.name}</Link> <span className="text-sm font-normal text-soft">{c.projectCount} {c.projectCount === 1 ? "project" : "projects"}</span></h3>
          <ul className="m-0 list-none p-0">{projects.data.filter((p) => p.clientId === c.id).map((p) => <ProjectRow key={p.id} p={p} />)}</ul>
        </section>
      ))}
    </Page>
  );
}

function WaitingForYou({ projects }: { projects: Project[] }) {
  const plans = useQuery<Run[]>({ queryKey: ["waiting"], queryFn: async () => (await read(agents.GET("/v1/waiting"))).runs });
  if (plans.error) return <Problem error={plans.error} retry={() => void plans.refetch()} />;
  if (!plans.data?.length) return <p className="m-0 text-soft">{plans.isPending ? "Checking…" : "Nothing needs your attention."}</p>;
  return <ul className="m-0 list-none p-0">{plans.data.map((r) => <li key={r.id} className="border-t border-line"><Link to="/projects/$projectId/dates" params={{ projectId: r.projectId }} className="flex justify-between gap-4 px-1 py-2.5 text-ink no-underline hover:bg-side"><span>Agree the plan: {r.title.toLowerCase()} from {r.files} {r.files === 1 ? "document" : "documents"}</span><span className="text-sm text-soft">{projects.find((p) => p.id === r.projectId)?.name}</span></Link></li>)}</ul>;
}

function NewClient({ onDone }: { onDone: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const [name, setName] = useState("");
  const add = useMutation({ mutationFn: () => read(core.POST("/v1/clients", { body: { name } })), onSuccess: async (c) => { await cache.invalidateQueries({ queryKey: ["clients"] }); onDone(); await go({ to: "/clients/$clientId", params: { clientId: c.id } }); } });
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (!add.isPending) add.mutate(); }} className="my-4 rounded-lg border border-line p-4">
      <Field label="Client name" value={name} onChange={(e) => setName(e.target.value)} required maxLength={200} autoFocus />
      {add.error && <Problem error={add.error} />}
      <div className="mt-3 flex justify-end gap-2"><Button quiet onClick={onDone}>Cancel</Button><Button type="submit" disabled={add.isPending || !name.trim()}>Add client</Button></div>
    </form>
  );
}

function ClientPage() {
  const { clientId } = clientRoute.useParams();
  const clients = useClients();
  const projects = useProjects();
  const [creating, setCreating] = useState(false);
  const client = clients.data?.find((c) => c.id === clientId);
  if (clients.isPending || projects.isPending) return <Page><Waiting>Opening the client…</Waiting></Page>;
  const error = clients.error ?? projects.error ?? (client ? null : new ApiError(404));
  if (error || !client) return <Page><Problem error={error} /></Page>;
  const mine = projects.data?.filter((p) => p.clientId === clientId) ?? [];
  return (
    <Page>
      <p className="m-0 text-sm text-soft">Clients</p>
      <div className="mb-4 flex items-center justify-between gap-4"><h1 className="m-0 text-xl font-semibold">{client.name}</h1>{!creating && <Button onClick={() => setCreating(true)}>Create project</Button>}</div>
      {creating && <NewProjectForm client={client} onCancel={() => setCreating(false)} />}
      {mine.length === 0 && !creating && <p className="text-soft">Create the first project for this client.</p>}
      <ul className="m-0 list-none p-0">{mine.map((p) => <ProjectRow key={p.id} p={p} />)}</ul>
      <p className="mt-4 text-sm text-soft">You see only the projects you can open.</p>
    </Page>
  );
}

function NewProjectForm({ client, onCancel }: { client: Client; onCancel: () => void }) {
  const go = useNavigate();
  const cache = useQueryClient();
  const [kind, setKind] = useState<Kind>("litigation");
  const [made, setMade] = useState<string>();
  const open = (projectId: string) => go({ to: "/projects/$projectId", params: { projectId } });
  const create = useMutation({
    mutationFn: (f: FormData) => { const v = (n: string) => String(f.get(n) ?? ""); return read(core.POST("/v1/projects", { body: { clientId: client.id, kind, name: v("name"), opposingParty: v("opposing"), court: v("court"), caseNumber: v("number") } })); },
    onSuccess: async (r) => { await Promise.all([cache.invalidateQueries({ queryKey: ["projects"] }), cache.invalidateQueries({ queryKey: ["clients"] })]); if (r.possibleConflict) setMade(r.id); else await open(r.id); },
  });
  if (made) return <div role="alert" className="my-4 rounded-lg bg-warn-bg p-4 text-warn"><p className="m-0 font-medium">Possible conflict with an existing client</p><p className="my-2 text-sm">The project was created and this was recorded. Ask your conflicts team before you add files.</p><Button quiet onClick={() => void open(made)}>Open project</Button></div>;
  return (
    <form onSubmit={(e: FormEvent<HTMLFormElement>) => { e.preventDefault(); if (!create.isPending) create.mutate(new FormData(e.currentTarget)); }} className="my-4 grid grid-cols-2 gap-4 rounded-lg border border-line p-4">
      <fieldset className="col-span-2 m-0 border-0 p-0"><legend className="mb-1 p-0 text-sm text-soft">Type</legend><div className="flex flex-wrap gap-2">{(Object.keys(kinds) as Kind[]).map((k) => <label key={k} className={`cursor-pointer rounded-md border px-3 py-1.5 text-sm has-focus-visible:outline-2 ${k === kind ? "border-accent bg-tint" : "border-line"}`}><input type="radio" name="kind" className="sr-only" checked={k === kind} onChange={() => setKind(k)} />{kinds[k]}</label>)}</div></fieldset>
      <div className="col-span-2"><Field label="Project name" name="name" required maxLength={200} autoFocus /></div>
      <Field label="Opposing party (optional)" name="opposing" maxLength={200} /><Field label="Court (optional)" name="court" maxLength={200} />
      <Field label="Case number (optional)" name="number" maxLength={100} />
      <p className="col-span-2 m-0 text-sm text-soft">Only you can see the project until you add people.</p>
      {create.error && <div className="col-span-2"><Problem error={create.error} /></div>}
      <div className="col-span-2 flex justify-end gap-2"><Button quiet onClick={onCancel}>Cancel</Button><Button type="submit" disabled={create.isPending}>Create project</Button></div>
    </form>
  );
}

function ProjectLayout() {
  const { projectId } = projectRoute.useParams();
  const project = useQuery(projectQuery(projectId));
  if (project.isPending) return <Page><Waiting>Opening the project…</Waiting></Page>;
  if (project.error) return <Page><Problem error={project.error} /></Page>;
  const p = project.data;
  return <>
    <header className="flex items-center justify-between gap-4 border-b border-line px-8 py-3"><div className="min-w-0"><p className="m-0 truncate text-sm text-soft"><Link to="/clients/$clientId" params={{ clientId: p.clientId }} className="text-soft">{p.clientName}</Link> / <Link to="/projects/$projectId" params={{ projectId }} className="font-medium text-ink no-underline">{p.name}</Link></p></div><Label>{kinds[p.kind]}{p.court && ` · ${p.court}`}</Label></header>
    <nav aria-label="Project" className="flex gap-5 border-b border-line px-8">{([["/projects/$projectId", "Threads", true], ["/projects/$projectId/findings", "Findings", false], ["/projects/$projectId/documents", "Documents", false], ["/projects/$projectId/dates", "Dates", false]] as const).map(([to, name, exact]) => <Link key={to} to={to} params={{ projectId }} activeOptions={{ exact }} className="border-b-2 border-transparent py-2 text-sm text-soft no-underline hover:text-ink" activeProps={{ className: "border-accent font-medium text-ink" }}>{name}</Link>)}</nav>
    <Outlet />
  </>;
}

function DocumentsPage() {
  const { projectId } = documentsRoute.useParams();
  const project = useQuery(projectQuery(projectId));
  return <Page>{project.data && <Documents project={project.data} />}</Page>;
}

function DatesPage() {
  const project = useQuery(projectQuery(datesRoute.useParams().projectId));
  return project.data ? <Dates key={project.data.id} project={project.data} /> : null;
}

function FindingsPage() {
  const project = useQuery(projectQuery(findingsRoute.useParams().projectId));
  return project.data ? <Findings key={project.data.id} project={project.data} /> : null;
}

function ProjectHome() {
  const { projectId } = projectRoute.useParams();
  const go = useNavigate();
  const project = useQuery(projectQuery(projectId));
  const threads = useThreads(projectId);
  const ask = useAsk(projectId, undefined, (threadId) => void go({ to: "/projects/$projectId/threads/$threadId", params: { projectId, threadId } }));
  const p = project.data;
  return (
    <Page>
      {p && p.role !== "viewer" && p.status === "active" && <AskBox label="Ask a legal question for this project" busy={ask.isPending} error={ask.error} onAsk={(text, lookIn) => ask.mutateAsync({ text, lookIn })} />}
      <h1 className="mb-1 mt-8 text-lg font-semibold">Threads</h1>
      {threads.isPending && <Waiting>Loading threads…</Waiting>}
      {threads.error && <Problem error={threads.error} retry={() => void threads.refetch()} />}
      {threads.data?.length === 0 && <p className="text-soft">Your questions and their answers will be kept here.</p>}
      <ul className="m-0 list-none p-0">{threads.data?.map((t) => <li key={t.id} className="border-t border-line"><Link to="/projects/$projectId/threads/$threadId" params={{ projectId, threadId: t.id }} className="flex justify-between gap-4 px-1 py-2.5 text-ink no-underline hover:bg-side"><span className="truncate">{t.title}</span><span className="shrink-0 text-sm text-soft">{day(t.createdAt)}</span></Link></li>)}</ul>
    </Page>
  );
}

function ThreadPage() {
  const { projectId, threadId } = threadRoute.useParams();
  const project = useQuery(projectQuery(projectId));
  return project.data ? <ThreadView key={threadId} project={project.data} threadId={threadId} /> : null;
}

const root = createRootRoute({ component: Shell, notFoundComponent: () => <Page><Problem error={new ApiError(404)} /></Page> });
const homeRoute = createRoute({ getParentRoute: () => root, path: "/", component: Home });
const clientRoute = createRoute({ getParentRoute: () => root, path: "/clients/$clientId", component: ClientPage });
const projectRoute = createRoute({ getParentRoute: () => root, path: "/projects/$projectId", component: ProjectLayout });
const projectHome = createRoute({ getParentRoute: () => projectRoute, path: "/", component: ProjectHome });
const documentsRoute = createRoute({ getParentRoute: () => projectRoute, path: "/documents", component: DocumentsPage });
const datesRoute = createRoute({ getParentRoute: () => projectRoute, path: "/dates", component: DatesPage });
const findingsRoute = createRoute({ getParentRoute: () => projectRoute, path: "/findings", component: FindingsPage });
const threadRoute = createRoute({ getParentRoute: () => projectRoute, path: "/threads/$threadId", component: ThreadPage });
const router = createRouter({ routeTree: root.addChildren([homeRoute, clientRoute, projectRoute.addChildren([projectHome, documentsRoute, datesRoute, findingsRoute, threadRoute])]) });
declare module "@tanstack/react-router" { interface Register { router: typeof router } }

createRoot(document.getElementById("root")!).render(<StrictMode><QueryClientProvider client={queries}><RouterProvider router={router} /></QueryClientProvider></StrictMode>);
