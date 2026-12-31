import {
  ApiError,
  core,
  type Deletion,
  type DeletionList,
  type DeletionRecord,
  type LegalHold,
  type Matter,
  read,
  type TrashedFile,
  type TrashedMatter,
  type EthicalWallTarget,
} from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Button, Eyebrow, Field, Label, ErrorNote, Waiting } from "./ui";
import { about, TargetPicker } from "./walls";

const day = (iso?: string) =>
  iso ? new Date(iso).toLocaleDateString("en-IN", { dateStyle: "medium", timeZone: "Asia/Kolkata" }) : "";
const status = (e: unknown) => (e instanceof ApiError ? e.status : 0);
const count = (n: number, one: string, many: string) => `${n.toLocaleString("en-IN")} ${n === 1 ? one : many}`;

/** What went wrong, with the legal hold in plain words. */
function Refused({ error }: { error: unknown }) {
  if (!error) return null;
  return status(error) === 409 ? (
    <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
      A legal hold applies, so nothing here can be deleted. Ask a firm admin.
    </p>
  ) : (
    <ErrorNote error={error} />
  );
}

/** Asks once more before something goes. */
function Sure({
  title,
  children,
  yes,
  busy,
  onYes,
  onNo,
}: {
  title: string;
  children: React.ReactNode;
  yes: string;
  busy: boolean;
  onYes: () => void;
  onNo: () => void;
}) {
  return (
    <div role="alertdialog" aria-label={title} className="mt-2 w-full rounded bg-side px-3 py-2.5 text-[13px]">
      <p className="m-0 mb-2">{children}</p>
      <Button disabled={busy} onClick={onYes}>
        {yes}
      </Button>{" "}
      <Button quiet onClick={onNo}>
        Cancel
      </Button>
    </div>
  );
}

export function TrashFile({ matterId, id, name }: { matterId: string; id: string; name: string }) {
  const cache = useQueryClient();
  const [sure, setSure] = useState(false);
  const go = useMutation({
    mutationFn: () =>
      read(core.PUT("/v1/matters/{matterId}/trash/{fileId}", { params: { path: { matterId, fileId: id } } })),
    onSuccess: () =>
      Promise.all(["files", "file-trash"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] }))),
  });
  if (!sure)
    return (
      <Button quiet aria-label={`Delete ${name}`} onClick={() => setSure(true)}>
        Delete
      </Button>
    );
  return (
    <>
      <Sure
        title={`Delete ${name}?`}
        yes="Put in the trash"
        busy={go.isPending}
        onYes={() => go.mutate()}
        onNo={() => {
          go.reset();
          setSure(false);
        }}
      >
        The file is gone at once from lists, searches and answers. It stays in the trash for a while and can be brought
        back. Answers already written stay, but lose their quotes from it when it is erased.
      </Sure>
      <Refused error={go.error} />
    </>
  );
}

export function FilesInTrash({ matterId, canEdit }: { matterId: string; canEdit: boolean }) {
  const cache = useQueryClient();
  const list = useQuery<TrashedFile[]>({
    queryKey: ["file-trash", matterId],
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/trash", { params: { path: { matterId } } }))).files,
  });
  const back = useMutation({
    mutationFn: (fileId: string) =>
      read(core.DELETE("/v1/matters/{matterId}/trash/{fileId}", { params: { path: { matterId, fileId } } })),
    onSettled: () =>
      Promise.all(["files", "file-trash"].map((k) => cache.invalidateQueries({ queryKey: [k, matterId] }))),
  });
  if (!list.data?.length) return null;
  return (
    <details className="mt-6 border-t border-line pt-3 text-[13px]">
      <summary className="cursor-pointer text-soft">Trash, {count(list.data.length, "file", "files")}</summary>
      <ul className="m-0 mt-2 list-none p-0">
        {list.data.map((f) => (
          <li key={f.id} className="flex flex-wrap items-center justify-between gap-3 border-t border-line py-2">
            <span className="min-w-0">
              <span className="block truncate">{f.name}</span>
              <span className="text-soft">
                Deleted by {f.trashedBy} on {day(f.trashedAt)}. Erased for good after {day(f.eraseAfter)}.
              </span>
            </span>
            {canEdit && (
              <Button
                quiet
                disabled={back.isPending}
                aria-label={`Bring back ${f.name}`}
                onClick={() => back.mutate(f.id)}
              >
                Bring back
              </Button>
            )}
          </li>
        ))}
      </ul>
      {back.error && <ErrorNote error={back.error} />}
    </details>
  );
}

/** The owner asks here. A firm admin decides. */
export function DeleteMatter({ matter }: { matter: Matter }) {
  const cache = useQueryClient();
  const [sure, setSure] = useState(false);
  const path = { params: { path: { matterId: matter.id } } };
  const now = useQuery<Deletion>({
    queryKey: ["deletion", matter.id],
    queryFn: () => read(core.GET("/v1/matters/{matterId}/deletion", path)),
  });
  const ask = useMutation({
    mutationFn: (want: boolean) =>
      read(
        want ? core.PUT("/v1/matters/{matterId}/deletion", path) : core.DELETE("/v1/matters/{matterId}/deletion", path),
      ),
    onSuccess: () => {
      setSure(false);
      return cache.invalidateQueries({ queryKey: ["deletion", matter.id] });
    },
  });
  const d = now.data;
  if (!d) return now.error ? <ErrorNote error={now.error} /> : null;
  return (
    <section className="mt-10 border-t border-line pt-4">
      <h2 className="m-0 text-base font-semibold">Delete this matter</h2>
      {d.held ? (
        <p className="m-0 mt-1 text-soft">
          A legal hold applies, on this matter, its client or a matter it was read together with, so this matter and its
          files cannot be deleted.
        </p>
      ) : d.askedBy ? (
        <div className="mt-1 flex flex-wrap items-center justify-between gap-3">
          <p className="m-0 text-soft">
            {d.askedBy} asked for this on {day(d.askedAt)}. A firm admin decides. Until then nothing changes.
          </p>
          <Button quiet disabled={ask.isPending} onClick={() => ask.mutate(false)}>
            Withdraw
          </Button>
        </div>
      ) : (
        <>
          <p className="m-0 mt-1 mb-3 text-soft">
            You ask, and a firm admin approves. The matter then closes for everyone and stays in the trash for{" "}
            {count(d.trashDays, "day", "days")}, where you can bring it back.
          </p>
          {!sure ? (
            <Button quiet onClick={() => setSure(true)}>
              Ask to delete
            </Button>
          ) : (
            <Sure
              title="Delete this matter?"
              yes="Ask to delete"
              busy={ask.isPending}
              onYes={() => ask.mutate(true)}
              onNo={() => setSure(false)}
            >
              After the time in the trash, all files, threads, tables, dates and notes of “{matter.name}” are erased for
              good.
            </Sure>
          )}
        </>
      )}
      <Refused error={ask.error} />
    </section>
  );
}

/** For owners, on the first page. It shows nothing when the trash is empty. */
export function MattersInTrash() {
  const cache = useQueryClient();
  const list = useQuery<TrashedMatter[]>({
    queryKey: ["trash"],
    queryFn: async () => (await read(core.GET("/v1/trash"))).matters,
  });
  const back = useMutation({
    mutationFn: (matterId: string) => read(core.DELETE("/v1/trash/{matterId}", { params: { path: { matterId } } })),
    onSettled: () =>
      Promise.all(["trash", "matters", "clients"].map((k) => cache.invalidateQueries({ queryKey: [k] }))),
  });
  if (!list.data?.length) return null;
  return (
    <section className="mb-8">
      <Eyebrow className="mb-2">In the trash</Eyebrow>
      <ul className="m-0 list-none border-b border-line p-0">
        {list.data.map((m) => (
          <li key={m.id} className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-2 py-2.5">
            <span>
              <span className="block">{m.name}</span>
              <span className="text-[13px] text-soft">
                {m.clientName}. Erased for good after {day(m.eraseAfter)}.
              </span>
            </span>
            <Button
              quiet
              disabled={back.isPending}
              aria-label={`Bring back ${m.name}`}
              onClick={() => back.mutate(m.id)}
            >
              Bring back
            </Button>
          </li>
        ))}
      </ul>
      {back.error && <ErrorNote error={back.error} />}
    </section>
  );
}

export const useDeletions = (wanted = true) =>
  useQuery<DeletionList>({ enabled: wanted, queryKey: ["deletions"], queryFn: () => read(core.GET("/v1/deletions")) });

export function Deletions() {
  const cache = useQueryClient();
  const all = useDeletions();
  const settle = () => cache.invalidateQueries({ queryKey: ["deletions"] });
  if (all.isPending) return <Waiting>Loading…</Waiting>;
  if (all.error) return <ErrorNote error={all.error} retry={() => void all.refetch()} />;
  const { deletions, trashDays } = all.data;
  const asked = deletions.filter((d) => d.state === "asked"),
    trash = deletions.filter((d) => d.state === "trash" || d.state === "erasing"),
    done = deletions.filter((d) => d.state === "erased");
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        A matter's owner asks for it to be deleted, and an admin other than the owner approves. You see its name only.
      </p>
      <TrashDays key={trashDays} days={trashDays} onDone={settle} />
      <Eyebrow className="mb-1">Waiting for a decision</Eyebrow>
      {asked.length === 0 && <p className="mt-0 text-soft">No requests.</p>}
      <ul className="m-0 mb-6 list-none p-0">
        {asked.map((d) => (
          <Request key={d.id} d={d} days={trashDays} onDone={settle} />
        ))}
      </ul>
      {trash.length > 0 && (
        <>
          <Eyebrow className="mb-1">In the trash</Eyebrow>
          <ul className="m-0 mb-6 list-none p-0">
            {trash.map((d) => (
              <li key={d.id} className="border-t border-line py-2.5">
                <span className="flex items-center gap-2">
                  <span className="font-medium">{d.matter}</span>
                  {d.held && <Label look="warn">Legal hold</Label>}
                  {d.state === "erasing" && <Label look="open">Being erased</Label>}
                </span>
                <span className="block text-[13px] text-soft">
                  {d.client}. Asked by {d.askedBy}, approved by {d.decidedBy}.{" "}
                  {d.held
                    ? "Kept while the legal hold lasts. It may be on a matter this one was read together with."
                    : d.state === "trash" && `Erased for good after ${day(d.eraseAfter)}. Its owner can bring it back.`}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      {done.length > 0 && (
        <>
          <Eyebrow className="mb-1">Records of what was erased</Eyebrow>
          <ul className="m-0 list-none p-0">
            {done.map((d) => (
              <li key={d.id} className="border-t border-line py-2.5">
                <span className="font-medium">
                  {d.isFile ? "One file of " : ""}
                  {d.matter}
                </span>
                <span className="block text-[13px] text-soft">
                  {d.client}. Erased on {day(d.erasedAt)}.{" "}
                  {d.isFile ? `Deleted by ${d.askedBy}` : `Asked by ${d.askedBy}, approved by ${d.decidedBy}`}.{" "}
                  {counted(d)}
                </span>
              </li>
            ))}
          </ul>
        </>
      )}
      <p className="text-[13px] text-soft">Backups still hold erased data until they expire, at most 35 days later.</p>
    </>
  );
}

function counted({ counts: c }: DeletionRecord) {
  return `${count(c.files ?? 0, "file", "files")}, ${count(c.passages ?? 0, "passage", "passages")}, ${count(c.stored ?? 0, "stored copy", "stored copies")} and ${count(c.work ?? 0, "record of work", "records of work")}.`;
}

function TrashDays({ days, onDone }: { days: number; onDone: () => Promise<unknown> }) {
  const [text, setText] = useState(String(days));
  const n = Number(text),
    fine = Number.isInteger(n) && n >= 1 && n <= 365;
  const save = useMutation({
    mutationFn: () => read(core.PUT("/v1/trash-days", { body: { days: n } })),
    onSuccess: onDone,
  });
  return (
    <form
      className="mb-6 flex flex-wrap items-end gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        if (fine) save.mutate();
      }}
    >
      <div className="w-44">
        <Field
          label="Days in the trash, 1 to 365"
          inputMode="numeric"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </div>
      <Button quiet type="submit" disabled={!fine || n === days || save.isPending}>
        Save
      </Button>
      <span className="pb-2 text-[13px] text-soft">Counts for what is deleted from now on.</span>
      {save.error && <ErrorNote error={save.error} />}
    </form>
  );
}

function Request({ d, days, onDone }: { d: DeletionRecord; days: number; onDone: () => Promise<unknown> }) {
  const [sure, setSure] = useState(false);
  const decide = useMutation({
    mutationFn: (approve: boolean) =>
      read(core.POST("/v1/deletions/{deletionId}", { params: { path: { deletionId: d.id } }, body: { approve } })),
    onSuccess: onDone,
  });
  return (
    <li className="border-t border-line py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span>
          <span className="flex items-center gap-2">
            <span className="font-medium">{d.matter}</span>
            {d.held && <Label look="warn">Legal hold</Label>}
          </span>
          <span className="block text-[13px] text-soft">
            {d.client}. Asked by {d.askedBy} on {day(d.askedAt)}.
          </span>
        </span>
        {d.mine ? (
          <span className="text-[13px] text-soft">
            You asked for this, so another admin decides. If you are the only one, make someone else an admin first.
          </span>
        ) : (
          !sure && (
            <span className="flex gap-2">
              <Button quiet disabled={d.held || decide.isPending} onClick={() => setSure(true)}>
                Approve
              </Button>
              <Button quiet disabled={decide.isPending} onClick={() => decide.mutate(false)}>
                Refuse
              </Button>
            </span>
          )
        )}
      </div>
      {sure && (
        <Sure
          title={`Delete ${d.matter}?`}
          yes="Approve deleting"
          busy={decide.isPending}
          onYes={() => decide.mutate(true)}
          onNo={() => setSure(false)}
        >
          The matter closes for everyone at once. After {count(days, "day", "days")} in the trash it is erased for good,
          with everything in it.
        </Sure>
      )}
      <Refused error={decide.error} />
    </li>
  );
}

export function Holds() {
  const cache = useQueryClient();
  const holds = useQuery<LegalHold[]>({
    queryKey: ["holds"],
    queryFn: async () => (await read(core.GET("/v1/legal-holds"))).holds,
  });
  const settle = () => Promise.all(["holds", "deletions"].map((k) => cache.invalidateQueries({ queryKey: [k] })));
  const id = useRef(crypto.randomUUID());
  const [target, setTarget] = useState<EthicalWallTarget | null>(null);
  const [reason, setReason] = useState("");
  const place = useMutation({
    mutationFn: () =>
      read(
        core.POST("/v1/legal-holds", {
          body: {
            id: id.current,
            ...(target?.matterId ? { matterId: target.matterId } : { clientId: target?.clientId }),
            reason: reason.trim(),
          },
        }),
      ),
    onSuccess: () => {
      id.current = crypto.randomUUID();
      setTarget(null);
      setReason("");
      return settle();
    },
  });
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        While a legal hold lasts, nothing of that matter or client can be deleted or erased, also what is already in the
        trash. The same goes for a matter that one thread read together with it. Two admins are needed to lift it.
      </p>
      <form
        className="mb-6 grid gap-3 rounded border border-line p-4 md:grid-cols-2"
        onSubmit={(e) => {
          e.preventDefault();
          place.mutate();
        }}
      >
        <TargetPicker label="Client or matter" target={target} onTarget={setTarget} />
        <Field
          label="Reason, kept for the firm's records"
          value={reason}
          maxLength={500}
          onChange={(e) => setReason(e.target.value)}
        />
        <div>
          <Button type="submit" disabled={!target || !reason.trim() || place.isPending}>
            Place hold
          </Button>
        </div>
        {place.error &&
          (status(place.error) === 409 ? (
            <p role="alert" className="m-0 text-[13px] text-warn">
              There is already a hold on this.
            </p>
          ) : status(place.error) === 400 ? (
            <p role="alert" className="m-0 text-[13px] text-warn">
              It is too late for a hold: part of this is being erased now.
            </p>
          ) : (
            <ErrorNote error={place.error} />
          ))}
      </form>
      {holds.isPending && <Waiting>Loading holds…</Waiting>}
      {holds.error && <ErrorNote error={holds.error} retry={() => void holds.refetch()} />}
      {holds.data?.length === 0 && <p className="text-soft">No legal holds.</p>}
      <ul className="m-0 list-none p-0">
        {holds.data?.map((h) => (
          <HoldLine key={h.id} hold={h} onDone={settle} />
        ))}
      </ul>
    </>
  );
}

function HoldLine({ hold: h, onDone }: { hold: LegalHold; onDone: () => Promise<unknown> }) {
  const lift = useMutation({
    mutationFn: () => read(core.DELETE("/v1/legal-holds/{holdId}", { params: { path: { holdId: h.id } } })),
    onSuccess: onDone,
  });
  return (
    <li className="flex flex-wrap items-start justify-between gap-3 border-t border-line py-3">
      <span className="min-w-0">
        <span className="font-medium">{h.name}</span>
        <span className="block text-[13px] text-soft">{about(h)}</span>
        <span className="mt-1 block text-[13px] break-words">{h.reason}</span>
        <span className="block text-xs text-soft">
          Placed by {h.placedBy} on {day(h.placedAt)}.{h.liftAskedBy && ` ${h.liftAskedBy} asked to lift it.`}
        </span>
      </span>
      {h.mine ? (
        <span className="text-[13px] text-soft">Waits for another admin to confirm</span>
      ) : (
        <Button
          quiet
          disabled={lift.isPending}
          aria-label={`${h.liftAskedBy ? "Confirm lifting" : "Ask to lift"} the hold on ${h.name}`}
          onClick={() => lift.mutate()}
        >
          {h.liftAskedBy ? "Confirm lifting" : "Ask to lift"}
        </Button>
      )}
      {lift.error && <ErrorNote error={lift.error} />}
    </li>
  );
}
