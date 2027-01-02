import { agents, core, type Matter, type MatterFile, type Paper, read, type Source } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useRef, useState } from "react";
import { canEdit, gone } from "./data";
import { ACCEPT, refuse, upload } from "./files";
import { SourcePanel } from "./thread";
import { Button, Eyebrow, ErrorNote, Field, Label, type Look, Waiting } from "./ui";

const priorities: Record<Paper["priority"], { name: string; look: Look }> = {
  high: { name: "High", look: "gap" },
  medium: { name: "Medium", look: "warn" },
  low: { name: "Low", look: "plain" },
};
const reading = new Set<MatterFile["status"]>(["uploading", "checking", "reading", "indexing"]);
type Change = { state: "needed" | "given" | "not_needed"; fileId?: string };

/** Whether the file given for a paper is still being read. Then nobody has to act yet. */
const onItsWay = (p: Paper, files: MatterFile[]) =>
  p.state === "given" && files.some((f) => f.id === p.fileId && reading.has(f.status));

/** The list as plain text, for a letter or an e-mail. Papers that are here, on their way or not needed are left out. */
export function asText(matterName: string, papers: Paper[], files: MatterFile[] = []): string {
  const wanted = papers.filter((p) => (p.state === "needed" || p.state === "given") && !onItsWay(p, files));
  return [
    `Papers still needed: ${matterName}`,
    "",
    ...wanted.map((p, i) => {
      const named = p.sources.map((s) => `${s.title}, page ${s.page}`).join("; ");
      return `${i + 1}. ${p.title} (${p.priority} priority${named && `; named in ${named}`})`;
    }),
  ].join("\n");
}

/** Papers the files name that are not in the matter, and what came of each. */
export function Requisitions({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const params = { path: { matterId: matter.id } };
  const edit = canEdit(matter);
  const [source, setSource] = useState<Source>();
  const [copied, setCopied] = useState<"yes" | "failed">();
  const files = useQuery<MatterFile[]>({
    queryKey: ["files", matter.id],
    queryFn: async () => (await read(core.GET("/v1/matters/{matterId}/files", { params }))).files,
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.some((f) => reading.has(f.status)) ? 1500 : false),
  });
  const statuses = (files.data ?? []).map((f) => f.id + f.status).join();
  const list = useQuery({
    // Asked again whenever a file changes, because a paper is here only once its file is read.
    queryKey: ["papers", matter.id, statuses],
    queryFn: () => read(agents.GET("/v1/matters/{matterId}/papers", { params })),
    placeholderData: (before) => before,
  });
  const papers = list.data?.papers ?? [];
  const all = files.data ?? [];
  const wanted = papers.filter((p) => p.state === "needed" || p.state === "given");
  const toAskFor = wanted.filter((p) => !onItsWay(p, all));
  const group = (name: string, shown: Paper[]) =>
    shown.length > 0 && (
      <section aria-label={name}>
        <Eyebrow as="h2">
          {name} · {shown.length}
        </Eyebrow>
        <ul className="m-0 mt-2 list-none border-b border-line p-0">
          {shown.map((p) => (
            <Row key={p.id} p={p} matterId={matter.id} files={files.data} edit={edit} onSource={setSource} />
          ))}
        </ul>
      </section>
    );
  const copy = () =>
    navigator.clipboard.writeText(asText(matter.name, papers, all)).then(
      () => setCopied("yes"),
      () => setCopied("failed"),
    );
  return (
    <div className="grid gap-8">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="m-0 text-base font-semibold">Requisition list</h2>
          <p className="m-0 text-sm text-soft">
            Papers the files name that are not in this matter. Add one and it is ticked off once it has been read.
          </p>
        </div>
        {toAskFor.length > 0 && (
          <span className="flex items-center gap-2">
            <span role="status" className="text-[13px] text-soft">
              {copied === "yes" ? "Copied" : copied === "failed" && "The browser did not allow copying."}
            </span>
            <Button quiet onClick={() => void copy()}>
              Copy list
            </Button>
          </span>
        )}
      </div>
      {list.isPending && <Waiting>Loading the list…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {files.error && <ErrorNote error={files.error} retry={() => void files.refetch()} />}
      {edit && list.isSuccess && (
        <AddPaper matterId={matter.id} onAdded={() => cache.invalidateQueries({ queryKey: ["papers", matter.id] })} />
      )}
      {list.isSuccess && wanted.length === 0 && (
        <p className="m-0 text-soft">
          {papers.length > 0
            ? "No paper is waited for."
            : list.data.looked
              ? "No missing paper was found. That does not show that every paper is here."
              : "Nobody has looked through the files yet."}{" "}
          {!list.data.looked && (
            <Link to="/matters/$matterId/findings" params={{ matterId: matter.id }} className="text-ink">
              Look for problems under Findings
            </Link>
          )}
        </p>
      )}
      {group("Still needed", wanted)}
      {group(
        "Here now",
        papers.filter((p) => p.state === "here"),
      )}
      {group(
        "Not needed",
        papers.filter((p) => p.state === "not_needed"),
      )}
      {source && <SourcePanel matterId={matter.id} source={source} onClose={() => setSource(undefined)} />}
    </div>
  );
}

function Row({
  p,
  matterId,
  files,
  edit,
  onSource,
}: {
  p: Paper;
  matterId: string;
  files?: MatterFile[];
  edit: boolean;
  onSource: (s: Source) => void;
}) {
  const cache = useQueryClient();
  const picker = useRef<HTMLInputElement>(null);
  const [refused, setRefused] = useState<string>();
  const changed = () =>
    Promise.all(
      ["papers", "files", "problems", "brief"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] })),
    );
  const mark = async (body: Change) => {
    await read(agents.PUT("/v1/papers/{itemId}", { params: { path: { itemId: p.id } }, body }));
  };
  const decide = useMutation({ mutationFn: mark, onSettled: changed });
  const give = useMutation({
    mutationFn: async (file: File) => mark({ state: "given", fileId: await upload(matterId, file) }),
    onSettled: changed,
  });
  const choose = (file?: File) => {
    if (!file) return;
    const why = /\.zip$/i.test(file.name) ? "Choose the paper itself, not a zip file." : refuse(file);
    setRefused(why);
    if (!why) give.mutate(file);
  };
  const file = files?.find((f) => f.id === p.fileId);
  const maybe = p.mayBe.flatMap((id) => files?.find((f) => f.id === id) ?? []);
  const waiting = p.state === "given" && (!files || (!!file && (reading.has(file.status) || file.status === "ready")));
  const busy = decide.isPending || give.isPending;
  const open = p.state === "needed" || p.state === "given";
  const link = (id: string, name: string) => (
    <Link to="/matters/$matterId/file" params={{ matterId }} search={{ file: id }} className="text-ink">
      {name}
    </Link>
  );
  let note: ReactNode;
  if (give.isPending) note = "Uploading…";
  else if (p.state === "here") note = file && <>Answered by {link(file.id, file.name)}</>;
  else if (p.state === "given" && files) {
    if (!file) note = "The file given for it is no longer in this matter.";
    else if (waiting) note = `Reading ${file.name}…`;
    else if (file.status === "duplicate" && file.sameAs)
      note = <>The file you gave is the same as {link(file.sameAs.id, file.sameAs.name)}, which was already here.</>;
    else if (file.status === "needs_password")
      note = `${file.name} needs a password. Open Files to type it. The paper is ticked off after that.`;
    else note = `${file.name} could not be used. ${file.problem ?? ""}`;
  }
  return (
    <li className="border-t border-line py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1 basis-72">
          <p className={`m-0 font-medium wrap-anywhere ${p.state === "not_needed" ? "text-soft" : ""}`}>{p.title}</p>
          {p.sources.map((s, i) => (
            <p key={i} className="m-0 mt-1 text-[13px] wrap-anywhere text-soft">
              “{s.quote}”{" "}
              <button
                type="button"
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
                className="cursor-pointer border-0 bg-transparent p-0 text-left text-ink underline decoration-line underline-offset-2 hover:decoration-ink"
              >
                {s.title}, page {s.page}
              </button>
            </p>
          ))}
          {p.foundBy === "lawyer" && <p className="m-0 mt-1 text-[13px] text-soft">Added by a lawyer</p>}
          {p.state === "needed" &&
            maybe.map((f) => (
              <p key={f.id} className="m-0 mt-2 flex flex-wrap items-center gap-2 text-[13px]">
                <span className="wrap-anywhere">This may be it: {link(f.id, f.title || f.name)}</span>
                {edit && (
                  <Button quiet disabled={busy} onClick={() => decide.mutate({ state: "given", fileId: f.id })}>
                    Yes, this is it<span className="sr-only">: {p.title}</span>
                  </Button>
                )}
              </p>
            ))}
          {note && (
            <p role="status" className="m-0 mt-1 text-[13px]">
              {note}
            </p>
          )}
          {refused && (
            <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
              {refused}
            </p>
          )}
          {give.error && <ErrorNote error={give.error} />}
          {decide.error && <ErrorNote error={decide.error} />}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {open && <Label look={priorities[p.priority].look}>{priorities[p.priority].name}</Label>}
          {p.state === "here" && <Label look="ok">Here</Label>}
          {p.state === "not_needed" && <Label>Not needed</Label>}
          {edit && open && !waiting && (
            <>
              {file?.status === "duplicate" && file.sameAs && (
                <Button
                  quiet
                  disabled={busy}
                  onClick={() => decide.mutate({ state: "given", fileId: file.sameAs?.id ?? "" })}
                >
                  Tick it off<span className="sr-only">: {p.title}</span>
                </Button>
              )}
              <input
                ref={picker}
                type="file"
                accept={ACCEPT.replace(",.zip", "")}
                aria-label={`Choose the file for: ${p.title}`}
                className="hidden"
                onChange={(e) => {
                  choose(e.target.files?.[0]);
                  e.target.value = "";
                }}
              />
              <Button quiet disabled={busy} onClick={() => picker.current?.click()}>
                Upload<span className="sr-only">: {p.title}</span>
              </Button>
              <Button quiet disabled={busy} onClick={() => decide.mutate({ state: "not_needed" })}>
                Not needed<span className="sr-only">: {p.title}</span>
              </Button>
            </>
          )}
          {edit && !open && (
            <Button quiet disabled={busy} onClick={() => decide.mutate({ state: "needed" })}>
              Undo<span className="sr-only">: {p.title}</span>
            </Button>
          )}
        </div>
      </div>
    </li>
  );
}

function AddPaper({ matterId, onAdded }: { matterId: string; onAdded: () => Promise<void> }) {
  const [title, setTitle] = useState("");
  const [priority, setPriority] = useState<Paper["priority"]>("medium");
  const [id, setId] = useState(() => crypto.randomUUID()); // sent again after a lost reply, it is added once
  const add = useMutation({
    mutationFn: () =>
      read(
        agents.POST("/v1/matters/{matterId}/papers", {
          params: { path: { matterId } },
          body: { id, title: title.trim(), priority },
        }),
      ),
    onSuccess: async () => {
      setTitle("");
      setId(crypto.randomUUID());
      await onAdded();
    },
  });
  return (
    <form
      className="flex flex-wrap items-end gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (title.trim()) add.mutate();
      }}
    >
      <div className="min-w-60 flex-1">
        <Field
          label="Another paper you need"
          maxLength={300}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
      </div>
      <label className="block text-[13px]">
        <span className="text-soft">Priority</span>
        <select
          value={priority}
          onChange={(e) => setPriority(e.target.value as Paper["priority"])}
          className="mt-1 block rounded border border-line bg-page px-3 py-2 text-sm text-ink"
        >
          <option value="high">High</option>
          <option value="medium">Medium</option>
          <option value="low">Low</option>
        </select>
      </label>
      <Button type="submit" disabled={!title.trim() || add.isPending}>
        Add to the list
      </Button>
      {add.error && <ErrorNote error={add.error} />}
    </form>
  );
}
