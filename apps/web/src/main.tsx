import { ApiError } from "@legalai/api-client";
import { QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { useMe } from "./data";
import {
  DatesTab,
  FilesTab,
  FindingsTab,
  MatterLayout,
  ActivityTab,
  RecordTab,
  PeopleTab,
  ContractPage,
  ContractsTab,
  DraftPage,
  DraftsTab,
  TablePage,
  TablesTab,
  ThreadPage,
  ThreadsTab,
  DashboardTab,
  FactsTab,
  RequisitionsTab,
  ReviewTab,
  WorkTab,
  WrittenDocumentPage,
} from "./matter";
import { LawReview } from "./lawreview";
import { LawThread, MyThreads } from "./mythreads";
import { Settings } from "./settings";
import { Skills } from "./skills";
import { Page, Shell } from "./shell";
import "./styles.css";
import { ControlCenter } from "./control";
import { Library, LibraryItemPage } from "./library";
import { SignInPage } from "./signin";
import { applyTheme, savedTheme } from "./theme";
import { ErrorNote, Waiting } from "./ui";
import { FilePage, placeFrom } from "./viewer";
import { ClientPage, NewThread, Workspaces } from "./workspaces";

const queries = new QueryClient({
  // A session that has ended takes the person back to sign-in, wherever they are.
  queryCache: new QueryCache({
    onError: (e, q) => {
      if (e instanceof ApiError && e.status === 401 && q.queryKey[0] !== "me")
        void queries.invalidateQueries({ queryKey: ["me"] });
    },
  }),
  defaultOptions: { queries: { retry: (n, e) => n < 2 && !(e instanceof ApiError && e.status < 500) } },
});

function App() {
  const me = useMe();
  if (me.isPending)
    return (
      <main className="p-10">
        <Waiting>Opening legalAI…</Waiting>
      </main>
    );
  if (me.error instanceof ApiError && me.error.status === 401) {
    return <SignInPage />;
  }
  if (!me.data)
    return (
      <main className="p-10">
        <ErrorNote error={me.error} retry={() => void me.refetch()} />
      </main>
    );
  if (me.data.isReviewer) return <LawReview me={me.data} />; // our own lawyers see no firm's work
  return (
    <Shell me={me.data}>
      <Outlet />
    </Shell>
  );
}

const root = createRootRoute({
  component: App,
  notFoundComponent: () => (
    <Page>
      <ErrorNote error={new ApiError(404)} />
    </Page>
  ),
});
const home = createRoute({ getParentRoute: () => root, path: "/", component: Workspaces });
const start = createRoute({
  getParentRoute: () => root,
  path: "/new",
  component: NewThread,
  validateSearch: (s: Record<string, unknown>): { matter?: string; with?: string } => ({
    ...(typeof s.matter === "string" && { matter: s.matter }),
    ...(typeof s.with === "string" && { with: s.with }),
  }),
});
const library = createRoute({ getParentRoute: () => root, path: "/library", component: Library });
const libraryItem = createRoute({ getParentRoute: () => root, path: "/library/$itemId", component: LibraryItemPage });
const skills = createRoute({ getParentRoute: () => root, path: "/skills", component: Skills });
const settings = createRoute({ getParentRoute: () => root, path: "/settings", component: Settings });
const preferences = createRoute({ getParentRoute: () => root, path: "/preferences", component: Settings }); // its earlier address
const myThreads = createRoute({ getParentRoute: () => root, path: "/threads", component: MyThreads });
const lawThread = createRoute({ getParentRoute: () => root, path: "/threads/$threadId", component: LawThread });
const control = createRoute({ getParentRoute: () => root, path: "/control", component: ControlCenter });
const client = createRoute({ getParentRoute: () => root, path: "/clients/$clientId", component: ClientPage });
const matter = createRoute({ getParentRoute: () => root, path: "/matters/$matterId", component: MatterLayout });
const dashboard = createRoute({ getParentRoute: () => matter, path: "/", component: DashboardTab });
const threads = createRoute({ getParentRoute: () => matter, path: "/threads", component: ThreadsTab });
const files = createRoute({ getParentRoute: () => matter, path: "/files", component: FilesTab });
const review = createRoute({ getParentRoute: () => matter, path: "/review", component: ReviewTab });
const requisitions = createRoute({
  getParentRoute: () => matter,
  path: "/requisitions",
  component: RequisitionsTab,
});
const facts = createRoute({ getParentRoute: () => matter, path: "/facts", component: FactsTab });
const dates = createRoute({ getParentRoute: () => matter, path: "/dates", component: DatesTab });
const findings = createRoute({ getParentRoute: () => matter, path: "/findings", component: FindingsTab });
const tables = createRoute({ getParentRoute: () => matter, path: "/tables", component: TablesTab });
const table = createRoute({ getParentRoute: () => matter, path: "/tables/$tableId", component: TablePage });
const drafts = createRoute({ getParentRoute: () => matter, path: "/drafts", component: DraftsTab });
const draft = createRoute({ getParentRoute: () => matter, path: "/drafts/$draftId", component: DraftPage });
const writtenDocument = createRoute({
  getParentRoute: () => matter,
  path: "/written-documents/$documentId",
  component: WrittenDocumentPage,
});
const contracts = createRoute({ getParentRoute: () => matter, path: "/contract-reviews", component: ContractsTab });
const contract = createRoute({
  getParentRoute: () => matter,
  path: "/contract-reviews/$reviewId",
  component: ContractPage,
});
const activity = createRoute({ getParentRoute: () => matter, path: "/activity", component: ActivityTab });
const record = createRoute({
  getParentRoute: () => matter,
  path: "/record",
  component: RecordTab,
  validateSearch: (s: Record<string, unknown>): { work?: string } =>
    typeof s.work === "string" && /^[a-z_]{1,20}:[0-9a-f-]{36}$/.test(s.work) ? { work: s.work } : {},
});
const people = createRoute({ getParentRoute: () => matter, path: "/people", component: PeopleTab });
const work = createRoute({ getParentRoute: () => matter, path: "/work", component: WorkTab });
const thread = createRoute({ getParentRoute: () => matter, path: "/threads/$threadId", component: ThreadPage });
const file = createRoute({
  getParentRoute: () => root,
  path: "/matters/$matterId/file",
  component: FilePage,
  validateSearch: placeFrom,
});
const router = createRouter({
  routeTree: root.addChildren([
    home,
    start,
    library,
    libraryItem,
    settings,
    preferences,
    myThreads,
    lawThread,
    skills,
    control,
    client,
    file,
    matter.addChildren([
      dashboard,
      facts,
      review,
      requisitions,
      threads,
      work,
      tables,
      table,
      drafts,
      draft,
      writtenDocument,
      contracts,
      contract,
      files,
      dates,
      findings,
      people,
      activity,
      record,
      thread,
    ]),
  ]),
});
declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}

applyTheme(savedTheme());
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queries}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
