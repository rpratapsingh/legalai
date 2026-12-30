import {
  ApiError,
  referenceOf,
  core,
  type MatterFile,
  type LibraryItem,
  type LibraryKind,
  type LibraryLine,
  type LibraryRule,
  type LibrarySection,
  type LibraryVersion,
  type NewLibraryItem,
  read,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { type ReactNode, useRef, useState } from "react";
import { called, usePeople } from "./access";
import { useMe, useMatters } from "./data";
import { Page } from "./shell";
import { Button, Dot, Eyebrow, Field, Label, ErrorNote, Waiting } from "./ui";

export const kindNames: Record<LibraryKind, { one: string; many: string; about: string }> = {
  template: { one: "Template", many: "Templates", about: "Sections with gaps that a draft fills" },
  clause: { one: "Clause", many: "Clauses", about: "One piece of standard wording" },
  playbook: { one: "Playbook", many: "Playbooks", about: "What the firm accepts in a contract, rule by rule" },
  skill: { one: "Skill", many: "Skills", about: "An instruction that anyone runs with / in the ask box" },
};
const kinds = Object.keys(kindNames) as LibraryKind[];
const day = (iso?: string) =>
  iso ? new Date(iso).toLocaleDateString("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" }) : "";
const overdue = (l: { reviewBy?: string }) =>
  !!l.reviewBy && l.reviewBy <= new Date().toLocaleDateString("en-CA", { timeZone: "Asia/Kolkata" });
export const status = (e: unknown) => (e instanceof ApiError ? e.status : 0);
const box = "mt-1 block w-full rounded border border-line bg-page px-2 py-2 text-sm text-ink";

export const useLibrary = (wanted = true) =>
  useQuery<LibraryLine[]>({
    enabled: wanted,
    queryKey: ["library"],
    queryFn: async () => (await read(core.GET("/v1/library"))).items,
  });
export const toDecide = (l: LibraryLine) => l.waiting > 0 && !l.mine;

/** A dot in the sidebar when an approver has something to decide. */
export function LibraryWaits() {
  const n = useLibrary().data?.filter(toDecide).length ?? 0;
  return n > 0 ? <Dot>{`${n} waiting for you`}</Dot> : null;
}

export function Library() {
  const me = useMe().data,
    all = useLibrary();
  const [kind, setKind] = useState<LibraryKind | "">("");
  const [name, setName] = useState("");
  const [adding, setAdding] = useState<LibraryKind | null>(null);
  const shown =
    all.data?.filter(
      (l) => (!kind || l.kind === kind) && `${l.title} ${l.about}`.toLowerCase().includes(name.trim().toLowerCase()),
    ) ?? [];
  const decide = me?.isLibraryApprover ? shown.filter(toDecide) : [],
    own = shown.filter((l) => !l.live && !decide.includes(l)),
    live = shown.filter((l) => l.live && !l.retired),
    retired = shown.filter((l) => l.retired);
  if (adding)
    return (
      <Page>
        <h1 className="m-0 text-2xl font-semibold tracking-tight">New {kindNames[adding].one.toLowerCase()}</h1>
        <p className="mt-1 mb-6 text-soft">
          Someone who approves library items looks at it before anyone is offered it.
        </p>
        <Editor kind={adding} onClose={() => setAdding(null)} />
      </Page>
    );
  return (
    <Page>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="m-0 text-2xl font-semibold tracking-tight">Firm library</h1>
          <p className="mt-1 mb-5 text-soft">
            Your firm's own wording and skills. Drafts, contract reviews and the ask box offer only what was approved.
          </p>
        </div>
        <label className="max-w-full text-[13px] text-soft">
          <span className="sr-only">Suggest a new item</span>
          <select
            value=""
            onChange={(e) => e.target.value && setAdding(e.target.value as LibraryKind)}
            className="max-w-full rounded border border-line bg-page px-3 py-2 text-ink"
          >
            <option value="">Suggest something new…</option>
            {kinds.map((k) => (
              <option key={k} value={k}>
                {kindNames[k].one}: {kindNames[k].about.toLowerCase()}
              </option>
            ))}
          </select>
        </label>
      </div>
      <div className="mb-5 flex flex-wrap items-center gap-4">
        <div role="group" aria-label="Kind" className="flex gap-4">
          {(["", ...kinds] as const).map((k) => (
            <button
              key={k}
              type="button"
              aria-pressed={kind === k}
              onClick={() => setKind(k)}
              className={`cursor-pointer border-0 bg-transparent p-0 ${kind === k ? "font-medium text-ink underline underline-offset-4" : "text-soft hover:text-ink"}`}
            >
              {k ? kindNames[k].many : "All"}
            </button>
          ))}
        </div>
        <input
          type="search"
          aria-label="Find in the library"
          placeholder="Find by name"
          maxLength={200}
          value={name}
          onChange={(e) => setName(e.target.value)}
          className="ml-auto w-56 rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink"
        />
      </div>
      {all.isPending && <Waiting>Loading the library…</Waiting>}
      {all.error && <ErrorNote error={all.error} retry={() => void all.refetch()} />}
      {all.data && shown.length === 0 && (
        <p className="text-soft">
          {all.data.length ? "Nothing matches." : "Nothing is here yet. Suggest the first item."}
        </p>
      )}
      <Lines title="Waiting for your decision" items={decide} />
      <Lines title="Approved" items={live} />
      <Lines title="Suggested, not approved yet" items={own} />
      <Lines title="Retired" items={retired} />
    </Page>
  );
}

function Lines({ title, items }: { title: string; items: LibraryLine[] }) {
  if (!items.length) return null;
  return (
    <section className="mb-7">
      <Eyebrow className="mb-1">{title}</Eyebrow>
      <ul className="m-0 list-none border-b border-line p-0">
        {items.map((l) => (
          <li key={l.id}>
            <Link
              to="/library/$itemId"
              params={{ itemId: l.id }}
              className="flex items-center justify-between gap-4 border-t border-line px-2 py-2.5 text-ink no-underline hover:bg-side"
            >
              <span className="min-w-0">
                <span className="block truncate font-medium">{l.title}</span>
                <span className="block truncate text-[13px] text-soft">{l.about || kindNames[l.kind].about}</span>
              </span>
              <span className="flex shrink-0 items-center gap-2">
                {l.live && l.waiting > 0 && <Label look="open">New version suggested</Label>}
                {l.live && !l.retired && overdue(l) && <Label look="warn">Look at it again</Label>}
                <Label>{kindNames[l.kind].one}</Label>
              </span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function LibraryItemPage() {
  const { itemId } = useParams({ strict: false }) as { itemId: string };
  const item = useQuery<LibraryItem>({
    queryKey: ["library", itemId],
    queryFn: () => read(core.GET("/v1/library/{itemId}", { params: { path: { itemId } } })),
  });
  if (item.isPending)
    return (
      <Page>
        <Waiting>Opening…</Waiting>
      </Page>
    );
  if (item.error)
    return (
      <Page>
        <ErrorNote error={item.error} />
      </Page>
    );
  return (
    <Page>
      <Item key={item.data.id} item={item.data} />
    </Page>
  );
}

export function Item({ item }: { item: LibraryItem }) {
  const cache = useQueryClient(),
    me = useMe().data;
  const live = item.versions.find((v) => v.id === item.liveVersion);
  const [openId, setOpenId] = useState((live ?? item.versions[0])?.id);
  const [editing, setEditing] = useState(false);
  const open = item.versions.find((v) => v.id === openId) ?? live ?? item.versions[0];
  const settle = () => cache.invalidateQueries({ queryKey: ["library"] });
  const retire = useMutation({
    mutationFn: () =>
      read(
        core.PUT("/v1/library/{itemId}/retired", {
          params: { path: { itemId: item.id } },
          body: { retired: !item.retired },
        }),
      ),
    onSuccess: settle,
  });
  if (!open) return null;
  if (editing)
    return (
      <>
        <h1 className="m-0 mb-5 text-2xl font-semibold tracking-tight">A new version of “{open.title}”</h1>
        <Editor kind={item.kind} itemId={item.id} from={open} onClose={() => setEditing(false)} />
      </>
    );
  return (
    <>
      <p className="m-0 text-[13px]">
        <Link to="/library" className="text-soft no-underline hover:underline">
          Firm library
        </Link>
      </p>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <h1 className="m-0 flex flex-wrap items-center gap-2 text-2xl font-semibold tracking-tight">
            {open.title}
            <Label>{kindNames[item.kind].one}</Label>
            {item.retired && <Label look="gap">Retired</Label>}
          </h1>
          <p className="m-0 mt-1 text-soft">{open.about}</p>
        </div>
        <span className="flex gap-2">
          <Button quiet onClick={() => setEditing(true)}>
            Suggest a change
          </Button>
          {me?.isLibraryApprover && live && (
            <Button quiet disabled={retire.isPending} onClick={() => retire.mutate()}>
              {item.retired ? "Offer it again" : "Retire"}
            </Button>
          )}
        </span>
      </div>
      {retire.error && <ErrorNote error={retire.error} />}
      <Owner item={item} may={!!me && (me.isLibraryApprover || me.id === item.ownerId)} onDone={settle} />
      <div className="mt-6 grid gap-8 md:grid-cols-[1fr_230px]">
        <div className="min-w-0">
          <State v={open} live={open.id === item.liveVersion} approver={!!me?.isLibraryApprover} onDone={settle} />
          <Body v={open} before={open.state === "suggested" ? live : undefined} />
        </div>
        <aside>
          <Eyebrow className="mb-1">Versions</Eyebrow>
          <ul className="m-0 list-none p-0">
            {item.versions.map((v) => (
              <li key={v.id}>
                <button
                  type="button"
                  aria-current={v.id === open.id}
                  onClick={() => setOpenId(v.id)}
                  className={`block w-full cursor-pointer border-0 border-l-2 bg-transparent py-1.5 pl-3 text-left text-[13px] ${v.id === open.id ? "border-l-accent bg-side" : "border-l-transparent hover:bg-side"}`}
                >
                  <span className="font-medium text-ink">Version {v.number}</span>{" "}
                  <span className="text-soft">{v.id === item.liveVersion ? "in use" : states[v.state]}</span>
                  <span className="block text-xs text-soft">
                    {v.madeBy}, {day(v.madeAt)}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </aside>
      </div>
    </>
  );
}

const states: Record<LibraryVersion["state"], string> = {
  suggested: "suggested",
  approved: "replaced",
  refused: "refused",
  withdrawn: "withdrawn",
};

function Owner({ item, may, onDone }: { item: LibraryItem; may: boolean; onDone: () => Promise<unknown> }) {
  const all = usePeople();
  const set = useMutation({
    mutationFn: (personId: string) =>
      read(core.PUT("/v1/library/{itemId}/owner", { params: { path: { itemId: item.id } }, body: { personId } })),
    onSuccess: onDone,
  });
  return (
    <p className="m-0 mt-2 text-[13px] text-soft">
      Owner:{" "}
      {may ? (
        <select
          aria-label="Owner"
          disabled={set.isPending}
          value={item.ownerId}
          onChange={(e) => set.mutate(e.target.value)}
          className="rounded border border-line bg-page px-1.5 py-0.5 text-ink"
        >
          {!all.data?.some((p) => p.id === item.ownerId) && <option value={item.ownerId}>{item.owner}</option>}
          {all.data
            ?.filter((p) => p.active || p.id === item.ownerId)
            .map((p) => (
              <option key={p.id} value={p.id}>
                {called(p)}
              </option>
            ))}
        </select>
      ) : (
        <span className="text-ink">{item.owner}</span>
      )}
      {set.error && <ErrorNote error={set.error} />}
    </p>
  );
}

function State({
  v,
  live,
  approver,
  onDone,
}: {
  v: LibraryVersion;
  live: boolean;
  approver: boolean;
  onDone: () => Promise<unknown>;
}) {
  const withdraw = useMutation({
    mutationFn: () => read(core.DELETE("/v1/library-versions/{versionId}", { params: { path: { versionId: v.id } } })),
    onSuccess: onDone,
  });
  if (v.state === "suggested")
    return (
      <div className="mb-5 rounded border border-line bg-side px-4 py-3 text-[13px]">
        <p className="m-0">
          Suggested by {v.madeBy} on {day(v.madeAt)}. Nobody is offered it yet.
          {v.fromMatter && (
            <strong> The wording comes from a matter: check that it names nobody and gives nothing away.</strong>
          )}
        </p>
        {v.mine ? (
          <p className="m-0 mt-2 flex flex-wrap items-center gap-3 text-soft">
            Someone else decides about your own suggestion.
            <Button quiet disabled={withdraw.isPending} onClick={() => withdraw.mutate()}>
              Withdraw
            </Button>
          </p>
        ) : (
          approver && <Decide v={v} onDone={onDone} />
        )}
        {withdraw.error && <ErrorNote error={withdraw.error} />}
      </div>
    );
  return (
    <p className="mt-0 mb-5 text-[13px] text-soft">
      {v.state === "withdrawn"
        ? `Withdrawn by ${v.madeBy}.`
        : `${v.state === "approved" ? "Approved" : "Refused"} by ${v.decidedBy} on ${day(v.decidedAt)}.`}
      {live && v.reviewBy && (
        <>
          {" "}
          To be looked at again by {day(v.reviewBy)}.
          {overdue(v) && (
            <>
              {" "}
              <Label look="warn">That day is over</Label>
            </>
          )}
        </>
      )}
      {v.note && <span className="mt-1 block text-ink">“{v.note}”</span>}
    </p>
  );
}

function Decide({ v, onDone }: { v: LibraryVersion; onDone: () => Promise<unknown> }) {
  const [note, setNote] = useState("");
  const [by, setBy] = useState(() => {
    const d = new Date();
    d.setFullYear(d.getFullYear() + 1);
    return d.toLocaleDateString("en-CA");
  });
  const decide = useMutation({
    mutationFn: (approve: boolean) =>
      read(
        core.POST("/v1/library-versions/{versionId}/decision", {
          params: { path: { versionId: v.id } },
          body: { approve, note: note.trim(), ...(approve ? { reviewBy: by } : {}) },
        }),
      ),
    onSuccess: onDone,
  });
  return (
    <div className="mt-3 grid gap-3 md:grid-cols-[1fr_170px]">
      <Field
        label="Note for the author, optional"
        maxLength={1000}
        value={note}
        onChange={(e) => setNote(e.target.value)}
      />
      <Field label="Look at it again by" type="date" value={by} onChange={(e) => setBy(e.target.value)} />
      <div className="flex gap-2">
        <Button disabled={!by || decide.isPending} onClick={() => decide.mutate(true)}>
          Approve
        </Button>
        <Button quiet disabled={decide.isPending} onClick={() => decide.mutate(false)}>
          Refuse
        </Button>
      </div>
      {decide.error && (
        <div className="md:col-span-2">
          {status(decide.error) === 409 ? (
            <p role="alert" className="m-0 text-warn">
              A newer version is approved already, so this one can only be refused.
            </p>
          ) : (
            <ErrorNote error={decide.error} />
          )}
        </div>
      )}
    </div>
  );
}

/** Wording with its gaps made visible. */
export function Wording({ text, as: Tag = "p" }: { text: string; as?: "p" | "span" }) {
  return (
    <Tag className="m-0 whitespace-pre-wrap">
      {text.split(/(\[\[[^\]]*\]\])/).map((part, i) =>
        part.startsWith("[[") ? (
          <mark key={i} className="rounded bg-warn-bg px-1 text-warn">
            <span className="sr-only">Gap: </span>
            {part.slice(2, -2)}
          </mark>
        ) : (
          part
        ),
      )}
    </Tag>
  );
}

const parts = (
  v: Pick<LibraryVersion, "sections" | "text" | "rules" | "format">,
): { key: string; title: string; node: ReactNode; plain: string }[] => [
  ...v.sections.map((s, i) => ({ key: `s${i}`, title: s.heading, node: <Wording text={s.text} />, plain: s.text })),
  ...(v.text ? [{ key: "t", title: "", node: <Wording text={v.text} />, plain: v.text }] : []),
  ...(v.format ? [{ key: "f", title: "Format to follow", node: <Wording text={v.format} />, plain: v.format }] : []),
  ...v.rules.map((r) => ({
    key: `r${r.topic}`,
    title: r.topic,
    plain: JSON.stringify(r),
    node: (
      <dl className="m-0 grid gap-x-4 gap-y-1.5 md:grid-cols-[130px_1fr]">
        {(
          [
            ["We want", r.position],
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
        {r.required && (
          <dd className="m-0 md:col-start-2">
            <Label look="open">Must be in the contract</Label>
          </dd>
        )}
      </dl>
    ),
  })),
];

/** A version's wording. Beside a suggestion, what it would change. */
function Body({ v, before }: { v: LibraryVersion; before?: LibraryVersion }) {
  const now = parts(v),
    old = before ? parts(before) : [];
  const same = (p: { title: string; plain: string }) => old.some((o) => o.title === p.title && o.plain === p.plain);
  const gone = old.filter((o) => !now.some((p) => p.title === o.title));
  return (
    <div className="flex flex-col gap-5">
      {now.map((p) => {
        const was = old.find((o) => o.title === p.title);
        return (
          <section key={p.key}>
            {(p.title || before) && (
              <h2 className="m-0 mb-1 flex items-center gap-2 text-[15px] font-semibold">
                {p.title && <Wording as="span" text={p.title} />}
                {before && !same(p) && <Label look="open">{was ? "Changed" : "New"}</Label>}
              </h2>
            )}
            {p.node}
            {before && was && !same(p) && (
              <details className="mt-1 text-[13px] text-soft">
                <summary className="cursor-pointer">What is in use now</summary>
                <div className="mt-1 border-l-2 border-line pl-3">{was.node}</div>
              </details>
            )}
          </section>
        );
      })}
      {gone.length > 0 && (
        <p className="m-0 text-[13px] text-warn">
          Left out of this version: {gone.map((g) => g.title || "the text").join(", ")}.
        </p>
      )}
    </div>
  );
}

const noRule: LibraryRule = { topic: "", position: "", fallback: "", never: "", clause: "", required: false };

type Unusable = "not_word" | "unreadable" | "too_big" | "empty";

/** Lets a person choose a Word file of one of their matters, where it was scanned already,
 *  and hands on what "bring" made of it. */
export function WordFile<T>({
  title,
  about,
  warning,
  tooLong,
  bring: fetch,
  onTaken,
  says,
}: {
  title: string;
  about: string;
  /** What is lost by it. */
  warning?: string;
  tooLong: string;
  bring: (matterId: string, fileId: string) => Promise<{ data?: T; error?: { reason: Unusable }; response: Response }>;
  onTaken: (got: T) => void;
  says: (got: T) => string;
}) {
  const [open, setOpen] = useState(false);
  const [matter, setMatter] = useState("");
  const [file, setFile] = useState("");
  const matters = useMatters();
  const files = useQuery<MatterFile[]>({
    queryKey: ["files", matter],
    enabled: open && !!matter,
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/files", { params: { path: { matterId: matter } } }))).files,
  });
  const word = files.data?.filter((f) => f.status === "ready" && /\.docx$/i.test(f.name)) ?? [];
  const unusable: Record<Unusable, string> = {
    not_word: "Only a Word file (.docx) can be used here.",
    unreadable: "This file could not be opened.",
    too_big: tooLong,
    empty: "There is no text in this file.",
  };
  const bring = useMutation({
    mutationFn: async (): Promise<{ got?: T; problem: string }> => {
      const { data, error, response } = await fetch(matter, file);
      if (data) return { got: data, problem: "" };
      if (response.status === 422 && error) return { problem: unusable[error.reason] };
      throw new ApiError(response.status, referenceOf(response));
    },
    onSuccess: ({ got }) => {
      if (got) onTaken(got);
    },
  });
  if (!open)
    return (
      <div>
        <Button quiet onClick={() => setOpen(true)}>
          {title}
        </Button>
      </div>
    );
  return (
    <fieldset className="m-0 rounded border border-line p-4 text-[13px]">
      <legend className="px-1 text-soft">{title}</legend>
      <p className="m-0 mb-3 text-soft">{about}</p>
      <div className="grid gap-3 md:grid-cols-2">
        <label className="text-soft">
          Matter
          <select
            value={matter}
            onChange={(e) => {
              setMatter(e.target.value);
              setFile("");
              bring.reset();
            }}
            className={box}
          >
            <option value="">Choose…</option>
            {matters.data?.map((p) => (
              <option key={p.id} value={p.id}>
                {p.clientName}: {p.name}
              </option>
            ))}
          </select>
        </label>
        <label className="text-soft">
          File
          <select
            value={file}
            disabled={!files.data}
            onChange={(e) => {
              setFile(e.target.value);
              bring.reset();
            }}
            className={box}
          >
            <option value="">{matter && files.data && !word.length ? "No Word file here" : "Choose…"}</option>
            {word.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
          </select>
        </label>
      </div>
      {(matters.error ?? files.error ?? bring.error) && (
        <ErrorNote error={matters.error ?? files.error ?? bring.error} />
      )}
      {bring.data && (
        <p role="status" className={`m-0 mt-3 ${bring.data.problem ? "text-warn" : ""}`}>
          {bring.data.problem || (bring.data.got && says(bring.data.got))}
        </p>
      )}
      <div className="mt-3 flex flex-wrap items-center gap-3">
        <Button disabled={!file || bring.isPending} onClick={() => bring.mutate()}>
          Use its wording
        </Button>
        {warning && <span className="text-soft">{warning}</span>}
      </div>
    </fieldset>
  );
}

/** Writes a suggestion. The same form serves a new item and a new version. */
export function Editor({
  kind,
  itemId,
  from,
  onClose,
}: {
  kind: LibraryKind;
  itemId?: string;
  from?: LibraryVersion;
  onClose: () => void;
}) {
  const cache = useQueryClient(),
    go = useNavigate();
  const ids = useRef({ id: itemId ?? crypto.randomUUID(), versionId: crypto.randomUUID() });
  const [title, setTitle] = useState(from?.title ?? "");
  const [about, setAbout] = useState(from?.about ?? "");
  const [text, setText] = useState(from?.text ?? "");
  const [format, setFormat] = useState(from?.format ?? "");
  const [sections, setSections] = useState<LibrarySection[]>(
    from?.sections.length ? from.sections : [{ heading: "", text: "" }],
  );
  const [rules, setRules] = useState<LibraryRule[]>(from?.rules.length ? from.rules : [noRule]);
  const [fromMatter, setFromMatter] = useState(false);
  const [clean, setClean] = useState(false);
  const [brought, setBrought] = useState(false); // the words were taken from a file of a matter
  const body: NewLibraryItem = {
    ...ids.current,
    kind,
    title: title.trim(),
    about: about.trim(),
    fromMatter,
    ...{ clause: { text }, skill: { text, format }, template: { sections }, playbook: { rules } }[kind],
  };
  const save = useMutation({
    mutationFn: () =>
      itemId
        ? read(core.POST("/v1/library/{itemId}/versions", { params: { path: { itemId } }, body }))
        : read(core.POST("/v1/library", { body })),
    onSuccess: async () => {
      await cache.invalidateQueries({ queryKey: ["library"] });
      onClose();
      if (!itemId) await go({ to: "/library/$itemId", params: { itemId: ids.current.id } });
    },
  });
  const full =
    !!title.trim() &&
    (kind === "clause" || kind === "skill"
      ? !!text.trim()
      : kind === "template"
        ? sections.every((s) => s.heading.trim() && s.text.trim())
        : rules.every((r) => r.topic.trim() && r.position.trim() && (!r.required || r.clause.trim())));
  const at = <T,>(list: T[], i: number, to: Partial<T>) => list.map((x, n) => (n === i ? { ...x, ...to } : x));
  const area = (label: string, value: string, set: (v: string) => void, max: number, rows = 3) => (
    <label className="block text-[13px] text-soft">
      {label}
      <textarea value={value} maxLength={max} rows={rows} onChange={(e) => set(e.target.value)} className={box} />
    </label>
  );
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save.mutate();
      }}
    >
      <Field
        label="Name"
        required
        maxLength={kind === "skill" ? 80 : 200}
        value={title}
        onChange={(e) => setTitle(e.target.value)}
      />
      <Field label="When to use it" maxLength={1000} value={about} onChange={(e) => setAbout(e.target.value)} />
      {kind !== "playbook" && (
        <p className="m-0 text-[13px] text-soft">
          Write a gap as <code>[[what belongs here]]</code>, for example <code>[[name of the tenant]]</code>.
        </p>
      )}
      {kind === "template" && (
        <WordFile
          title="Start from a Word file"
          about="Choose a file that is in one of your matters. Its headings become sections. Tables, headers, footers and pictures lose their layout or are left out."
          warning="This replaces the sections below."
          tooLong="This file has too many sections for one template."
          bring={async (matterId, fileId) =>
            core.GET("/v1/matters/{matterId}/files/{fileId}/template", { params: { path: { matterId, fileId } } })
          }
          says={({ sections: s }) =>
            `${s.length === 1 ? "One section was" : `${s.length} sections were`} filled in below. Replace every name, sum and date with a gap.`
          }
          onTaken={({ sections: s }) => {
            setSections(s);
            setFromMatter(true);
            setBrought(true);
            setClean(false);
          }}
        />
      )}
      {kind === "clause" && area("Wording", text, setText, 20000, 8)}
      {kind === "skill" && area("What to do", text, setText, 2000, 5)}
      {kind === "skill" && area("Format to follow, optional", format, setFormat, 12000, 10)}
      {kind === "template" &&
        sections.map((s, i) => (
          <fieldset key={i} className="m-0 flex flex-col gap-3 rounded border border-line p-4">
            <legend className="sr-only">Section {i + 1}</legend>
            <Field
              label={`Section ${i + 1}, heading`}
              maxLength={200}
              value={s.heading}
              onChange={(e) => setSections(at(sections, i, { heading: e.target.value }))}
            />
            {area("Wording", s.text, (v) => setSections(at(sections, i, { text: v })), 20000, 5)}
            {sections.length > 1 && (
              <div>
                <Button
                  quiet
                  aria-label={`Remove section ${i + 1}`}
                  onClick={() => setSections(sections.filter((_, n) => n !== i))}
                >
                  Remove
                </Button>
              </div>
            )}
          </fieldset>
        ))}
      {kind === "template" && (
        <div>
          <Button
            quiet
            disabled={sections.length >= 60}
            onClick={() => setSections([...sections, { heading: "", text: "" }])}
          >
            Add a section
          </Button>
        </div>
      )}
      {kind === "playbook" &&
        rules.map((r, i) => (
          <fieldset key={i} className="m-0 flex flex-col gap-3 rounded border border-line p-4">
            <legend className="sr-only">Rule {i + 1}</legend>
            <Field
              label={`Rule ${i + 1}, what it is about`}
              maxLength={120}
              value={r.topic}
              onChange={(e) => setRules(at(rules, i, { topic: e.target.value }))}
            />
            {area("What we want", r.position, (v) => setRules(at(rules, i, { position: v })), 2000, 2)}
            {area("What we can still accept", r.fallback, (v) => setRules(at(rules, i, { fallback: v })), 2000, 2)}
            {area("What we never accept", r.never, (v) => setRules(at(rules, i, { never: v })), 2000, 2)}
            {area("Wording to use", r.clause, (v) => setRules(at(rules, i, { clause: v })), 5000)}
            <label className="flex items-center gap-2 text-[13px]">
              <input
                type="checkbox"
                checked={r.required}
                onChange={(e) => setRules(at(rules, i, { required: e.target.checked }))}
              />
              A contract without this is incomplete
              {r.required && !r.clause.trim() && <span className="text-warn">Give the wording to add.</span>}
            </label>
            {rules.length > 1 && (
              <div>
                <Button
                  quiet
                  aria-label={`Remove rule ${i + 1}`}
                  onClick={() => setRules(rules.filter((_, n) => n !== i))}
                >
                  Remove
                </Button>
              </div>
            )}
          </fieldset>
        ))}
      {kind === "playbook" && (
        <div>
          <Button quiet disabled={rules.length >= 60} onClick={() => setRules([...rules, noRule])}>
            Add a rule
          </Button>
        </div>
      )}
      <div className="rounded bg-side px-4 py-3 text-[13px]">
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={fromMatter}
            disabled={brought}
            onChange={(e) => {
              setFromMatter(e.target.checked);
              setClean(false);
            }}
          />
          This wording comes from a matter
        </label>
        {fromMatter && (
          <label className="mt-2 flex items-center gap-2">
            <input type="checkbox" checked={clean} onChange={(e) => setClean(e.target.checked)} />I took out names, sums
            and everything else that could point to the client. Everyone in the firm can read the library.
          </label>
        )}
      </div>
      {save.error &&
        (status(save.error) === 400 ? (
          <p role="alert" className="m-0 text-[13px] text-warn">
            Something is missing, or a gap is not closed with ]].
          </p>
        ) : (
          <ErrorNote error={save.error} />
        ))}
      <div className="flex gap-2">
        <Button type="submit" disabled={!full || (fromMatter && !clean) || save.isPending}>
          Suggest it
        </Button>
        <Button quiet onClick={onClose}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
