import { ApiError, core, type Document, type Folder, type Kind, type Project, read } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { type FormEvent, useState } from "react";
import { Button, Field, Problem } from "./ui";

/** What is open in the list on the left: everything, files in no folder, or one folder. */
export type Shelf = "all" | "none" | (string & {});

const usual: Record<Kind, string[]> = {
  litigation: ["Pleadings", "Evidence", "Orders", "Applications", "Correspondence"],
  due_diligence: ["Corporate records", "Contracts", "Property", "Employment", "Disputes", "Approvals"],
  contract: ["Drafts", "Signed copies", "Negotiation notes", "Correspondence"],
  advisory: ["Instructions", "Research", "Opinions", "Correspondence"],
};
/** The usual folders for this type of matter that it does not have yet. */
export const suggested = (kind: Kind, have: Folder[]) =>
  usual[kind].filter((n) => !have.some((f) => f.name.toLowerCase() === n.toLowerCase()));

export const useFolders = (projectId: string) =>
  useQuery<Folder[]>({
    queryKey: ["folders", projectId],
    queryFn: async () =>
      (await read(core.GET("/v1/projects/{projectId}/folders", { params: { path: { projectId } } }))).folders,
  });

export const inside = (docs: Document[], shelf: Shelf) =>
  shelf === "all" ? docs : docs.filter((d) => (shelf === "none" ? !d.folderId : d.folderId === shelf));

function NameForm({
  label,
  start = "",
  button,
  busy,
  error,
  onSave,
  onCancel,
}: {
  label: string;
  start?: string;
  button: string;
  busy: boolean;
  error: unknown;
  onSave: (name: string) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(start);
  const save = (e: FormEvent) => {
    e.preventDefault();
    if (!busy && name.trim()) onSave(name.trim());
  };
  return (
    <form onSubmit={save} className="my-2 max-w-sm">
      <Field label={label} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} required autoFocus />
      {error instanceof ApiError && error.status === 409 ? (
        <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
          This matter already has a folder with that name.
        </p>
      ) : error ? (
        <Problem error={error} />
      ) : null}
      <div className="mt-2 flex gap-2">
        <Button type="submit" disabled={busy || !name.trim()}>
          {button}
        </Button>
        <Button quiet onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}

const row =
  "flex w-full cursor-pointer items-center justify-between gap-2 border-0 border-l-2 bg-transparent py-1.5 pr-2 pl-3 text-left text-[13px] text-ink hover:bg-side";

export function Folders({
  project,
  docs,
  folders,
  canEdit,
  shelf,
  onShelf,
}: {
  project: Project;
  docs: Document[];
  folders: Folder[];
  canEdit: boolean;
  shelf: Shelf;
  onShelf: (s: Shelf) => void;
}) {
  const cache = useQueryClient();
  const projectId = project.id;
  const [adding, setAdding] = useState(false);
  const changed = () => cache.invalidateQueries({ queryKey: ["folders", projectId] });
  const add = useMutation({
    mutationFn: async (names: string[]) => {
      for (const name of names)
        await read(core.POST("/v1/projects/{projectId}/folders", { params: { path: { projectId } }, body: { name } }));
    },
    onSuccess: () => setAdding(false),
    onSettled: changed,
  });
  const ideas = canEdit ? suggested(project.kind, folders) : [];
  const shelves: [Shelf, string][] = [
    ["all", "All files"],
    ...folders.map((f): [Shelf, string] => [f.id, f.name]),
    ...(folders.length ? [["none", "Not in a folder"] as [Shelf, string]] : []),
  ];
  if (!folders.length && !canEdit) return null;
  return (
    <nav aria-label="Folders" className="w-full shrink-0 md:w-[200px]">
      {folders.length > 0 && (
        <ul className="m-0 list-none p-0">
          {shelves.map(([id, name]) => (
            <li key={id}>
              <button
                type="button"
                aria-current={shelf === id || undefined}
                onClick={() => onShelf(id)}
                className={`${row} ${shelf === id ? "border-l-accent bg-side font-medium" : "border-l-transparent"}`}
              >
                <span className="truncate">{name}</span>
                <span className="text-xs text-soft">
                  {inside(docs, id).length}
                  <span className="sr-only"> files</span>
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {canEdit &&
        (adding ? (
          <NameForm
            label="Folder name"
            button="Add folder"
            busy={add.isPending}
            error={add.error}
            onSave={(n) => add.mutate([n])}
            onCancel={() => {
              add.reset();
              setAdding(false);
            }}
          />
        ) : (
          <Button
            quiet
            className="my-2"
            onClick={() => {
              add.reset();
              setAdding(true);
            }}
          >
            New folder
          </Button>
        ))}
      {!adding && ideas.length > 0 && (
        <div className="mt-1 text-[13px] text-soft">
          <p className="m-0 mb-1.5">Usual for this type of matter:</p>
          <div className="flex flex-wrap gap-1.5">
            {ideas.map((n) => (
              <button
                key={n}
                type="button"
                disabled={add.isPending}
                onClick={() => add.mutate([n])}
                aria-label={`Add folder ${n}`}
                className="cursor-pointer rounded border border-line bg-page px-2 py-0.5 text-xs text-ink hover:bg-side disabled:opacity-50"
              >
                + {n}
              </button>
            ))}
            {ideas.length > 1 && (
              <button
                type="button"
                disabled={add.isPending}
                onClick={() => add.mutate(ideas)}
                className="cursor-pointer border-0 bg-transparent px-1 py-0.5 text-xs text-ink underline disabled:opacity-50"
              >
                Add all
              </button>
            )}
          </div>
          {add.error && <Problem error={add.error} />}
        </div>
      )}
    </nav>
  );
}

/** The open folder's name, with what can be done to it. Only an empty one can be deleted. */
export function FolderHead({
  projectId,
  folder,
  files,
  canEdit,
  onGone,
}: {
  projectId: string;
  folder: Folder;
  files: number;
  canEdit: boolean;
  onGone: () => void;
}) {
  const cache = useQueryClient();
  const [renaming, setRenaming] = useState(false);
  const params = { path: { projectId, folderId: folder.id } };
  const done = () =>
    Promise.all(["folders", "documents"].map((k) => cache.invalidateQueries({ queryKey: [k, projectId] })));
  const rename = useMutation({
    mutationFn: (name: string) =>
      read(core.PUT("/v1/projects/{projectId}/folders/{folderId}", { params, body: { name } })),
    onSuccess: async () => {
      await done();
      setRenaming(false);
    },
  });
  const remove = useMutation({
    mutationFn: () => read(core.DELETE("/v1/projects/{projectId}/folders/{folderId}", { params })),
    onSuccess: async () => {
      onGone();
      await done();
    },
    onError: done,
  });
  if (renaming)
    return (
      <NameForm
        label="New name"
        start={folder.name}
        button="Rename"
        busy={rename.isPending}
        error={rename.error}
        onSave={(n) => rename.mutate(n)}
        onCancel={() => {
          rename.reset();
          setRenaming(false);
        }}
      />
    );
  return (
    <>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <h3 className="m-0 mr-1 min-w-0 truncate text-sm font-semibold">{folder.name}</h3>
        {canEdit && (
          <>
            <Button quiet onClick={() => setRenaming(true)}>
              Rename
            </Button>
            {files === 0 && (
              <Button quiet disabled={remove.isPending} onClick={() => remove.mutate()}>
                Delete folder
              </Button>
            )}
          </>
        )}
      </div>
      {remove.error instanceof ApiError && remove.error.status === 409 ? (
        <p role="alert" className="text-[13px] text-warn">
          Someone has just put a file in this folder, so it was not deleted.
        </p>
      ) : remove.error ? (
        <Problem error={remove.error} />
      ) : null}
    </>
  );
}

/** Shown while files are ticked. */
export function MoveBar({
  projectId,
  ids,
  folders,
  onDone,
}: {
  projectId: string;
  ids: string[];
  folders: Folder[];
  onDone: () => void;
}) {
  const cache = useQueryClient();
  const [to, setTo] = useState(folders[0]?.id ?? "");
  const move = useMutation({
    mutationFn: () =>
      read(
        core.POST("/v1/projects/{projectId}/documents/move", {
          params: { path: { projectId } },
          body: { documentIds: ids, ...(to ? { folderId: to } : {}) },
        }),
      ),
    onSuccess: async () => {
      await cache.invalidateQueries({ queryKey: ["documents", projectId] });
      onDone();
    },
  });
  return (
    <div className="mb-2 rounded bg-side px-3 py-2 text-[13px]">
      <div className="flex flex-wrap items-center gap-2">
        <span>
          {ids.length} {ids.length === 1 ? "file" : "files"} chosen
        </span>
        <label className="text-soft">
          Move to{" "}
          <select
            value={to}
            onChange={(e) => setTo(e.target.value)}
            className="rounded border border-line bg-page px-1.5 py-1.5 text-ink"
          >
            {folders.map((f) => (
              <option key={f.id} value={f.id}>
                {f.name}
              </option>
            ))}
            <option value="">No folder</option>
          </select>
        </label>
        <Button disabled={move.isPending} onClick={() => move.mutate()}>
          Move
        </Button>
        <Button quiet onClick={onDone}>
          Cancel
        </Button>
      </div>
      {move.error && <Problem error={move.error} />}
    </div>
  );
}
