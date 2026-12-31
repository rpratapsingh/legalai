import { ApiError, core, read, type EthicalWall, type EthicalWallTarget } from "@legalai/api-client";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useDeferredValue, useRef, useState } from "react";
import { people, useGroups, usePeople } from "./access";
import { TwoMattersSwitch } from "./twomatters";
import { Button, Field, Label, ErrorNote, Waiting } from "./ui";

export const about = (t: { matterId?: string; clientName: string }) =>
  t.matterId ? `A matter of ${t.clientName}` : "A client and all its matters, also future ones";
const status = (e: unknown) => (e instanceof ApiError ? e.status : 0);

/** Walls between people and matters. An admin sees names here and nothing else. */
export function Walls({ myId }: { myId: string }) {
  const cache = useQueryClient();
  const walls = useQuery<EthicalWall[]>({
    queryKey: ["walls"],
    queryFn: async () => (await read(core.GET("/v1/ethical-walls"))).walls,
  });
  const settle = () => Promise.all(["walls", "orphans"].map((k) => cache.invalidateQueries({ queryKey: [k] })));
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        A wall keeps a person or a group away from a matter or a whole client, whatever else they were given. It applies
        at once, and they are not told about it.
      </p>
      <TwoMattersSwitch />
      <NewWall myId={myId} onDone={settle} />
      {walls.isPending && <Waiting>Loading walls…</Waiting>}
      {walls.error && <ErrorNote error={walls.error} retry={() => void walls.refetch()} />}
      {walls.data?.length === 0 && <p className="text-soft">No walls yet.</p>}
      <ul className="m-0 list-none p-0">
        {walls.data?.map((w) => (
          <WallLine key={w.id} wall={w} onDone={settle} />
        ))}
      </ul>
      <p className="text-[13px] text-soft">
        A wall that concerns you is never shown to you. Another admin looks after it.
      </p>
    </>
  );
}

function NewWall({ myId, onDone }: { myId: string; onDone: () => Promise<unknown> }) {
  const all = usePeople(),
    groups = useGroups();
  const id = useRef(crypto.randomUUID());
  const [who, setWho] = useState("");
  const [target, setTarget] = useState<EthicalWallTarget | null>(null);
  const [reason, setReason] = useState("");
  const add = useMutation({
    mutationFn: () => {
      const [kind, whoId] = who.split(":");
      return read(
        core.POST("/v1/ethical-walls", {
          body: {
            id: id.current,
            ...(kind === "group" ? { groupId: whoId } : { personId: whoId }),
            ...(target?.matterId ? { matterId: target.matterId } : { clientId: target?.clientId }),
            reason: reason.trim(),
          },
        }),
      );
    },
    onSuccess: () => {
      id.current = crypto.randomUUID();
      setWho("");
      setTarget(null);
      setReason("");
      return onDone();
    },
  });
  const others = all.data?.filter((p) => p.active && p.id !== myId) ?? [],
    teams = groups.data?.filter((g) => !g.members.includes(myId)) ?? [];
  return (
    <form
      className="mb-6 grid gap-3 rounded border border-line p-4 md:grid-cols-2"
      onSubmit={(e) => {
        e.preventDefault();
        add.mutate();
      }}
    >
      <label className="block text-[13px] text-soft">
        Keep away
        <select
          value={who}
          onChange={(e) => setWho(e.target.value)}
          className="mt-1 block w-full rounded border border-line bg-page px-2 py-2 text-sm text-ink"
        >
          <option value="">Choose a person or group…</option>
          {others.length > 0 && (
            <optgroup label="People">
              {others.map((p) => (
                <option key={p.id} value={`person:${p.id}`}>
                  {p.name ? `${p.name}, ${p.email}` : p.email}
                </option>
              ))}
            </optgroup>
          )}
          {teams.length > 0 && (
            <optgroup label="Groups">
              {teams.map((g) => (
                <option key={g.id} value={`group:${g.id}`}>
                  {g.name}, {people(g.members.length)}
                </option>
              ))}
            </optgroup>
          )}
        </select>
      </label>
      <TargetPicker label="From which client or matter" target={target} onTarget={setTarget} />
      <Field
        label="Reason, kept for the firm's records"
        value={reason}
        maxLength={500}
        onChange={(e) => setReason(e.target.value)}
      />
      <div className="flex items-end">
        <Button type="submit" disabled={!who || !target || !reason.trim() || add.isPending}>
          Add wall
        </Button>
      </div>
      {add.error &&
        (status(add.error) === 409 ? (
          <p role="alert" className="m-0 text-[13px] text-warn md:col-span-2">
            This wall already exists.
          </p>
        ) : (
          <div className="md:col-span-2">
            <ErrorNote error={add.error} />
          </div>
        ))}
    </form>
  );
}

/** Finds a client or a matter by its name, and shows nothing else about it. */
export function TargetPicker({
  label,
  target,
  onTarget,
}: {
  label: string;
  target: EthicalWallTarget | null;
  onTarget: (t: EthicalWallTarget | null) => void;
}) {
  const [search, setSearch] = useState("");
  const name = useDeferredValue(search.trim());
  const found = useQuery<EthicalWallTarget[]>({
    queryKey: ["wall-targets", name],
    enabled: name.length > 1 && !target,
    placeholderData: keepPreviousData,
    queryFn: async () => (await read(core.GET("/v1/wall-targets", { params: { query: { name } } }))).targets,
  });
  if (target)
    return (
      <div className="text-[13px] text-soft">
        {label}
        <div className="mt-1 flex items-center justify-between gap-2 rounded border border-line px-2 py-1 text-sm text-ink">
          <span className="min-w-0">
            <span className="block truncate font-medium">{target.name}</span>
            <span className="block truncate text-xs text-soft">{about(target)}</span>
          </span>
          <Button
            quiet
            onClick={() => {
              setSearch("");
              onTarget(null);
            }}
          >
            Change
          </Button>
        </div>
      </div>
    );
  return (
    <div>
      <Field
        label={label}
        value={search}
        maxLength={200}
        placeholder="Type part of its name"
        onChange={(e) => setSearch(e.target.value)}
      />
      {name.length > 1 && found.data && (
        <ul
          aria-label="Found clients and matters"
          className="m-0 mt-1 max-h-56 list-none overflow-y-auto rounded border border-line p-0"
        >
          {found.data.length === 0 && <li className="px-2 py-2 text-[13px] text-soft">Nothing with that name.</li>}
          {found.data.map((t) => (
            <li key={t.matterId ?? t.clientId}>
              <button
                type="button"
                onClick={() => onTarget(t)}
                className="block w-full cursor-pointer border-0 bg-transparent px-2 py-1.5 text-left text-sm text-ink hover:bg-side"
              >
                {t.name}
                <span className="block text-xs text-soft">{about(t)}</span>
              </button>
            </li>
          ))}
        </ul>
      )}
      {found.error && <ErrorNote error={found.error} />}
    </div>
  );
}

function WallLine({ wall: w, onDone }: { wall: EthicalWall; onDone: () => Promise<unknown> }) {
  const [sure, setSure] = useState(false);
  const lift = useMutation({
    mutationFn: () => read(core.DELETE("/v1/ethical-walls/{wallId}", { params: { path: { wallId: w.id } } })),
    onSuccess: onDone,
  });
  return (
    <li className="border-t border-line py-3">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <span className="min-w-0">
          <span className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{w.who}</span>
            {w.groupId && <Label>Group</Label>}
            <span className="text-soft">kept away from</span>
            <span className="font-medium">{w.target}</span>
          </span>
          <span className="block text-[13px] text-soft">{about(w)}</span>
          <span className="mt-1 block text-[13px] break-words">{w.reason}</span>
          <span className="block text-xs text-soft">
            Added by {w.createdBy} on {new Date(w.createdAt).toLocaleDateString("en-IN", { dateStyle: "medium" })}
          </span>
        </span>
        {!sure && (
          <Button quiet aria-label={`Lift the wall between ${w.who} and ${w.target}`} onClick={() => setSure(true)}>
            Lift
          </Button>
        )}
      </div>
      {sure && (
        <div role="alertdialog" aria-label="Lift this wall?" className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]">
          <p className="m-0 mb-2">
            {w.who} can open this again at once wherever they were added. The record of the wall is kept.
          </p>
          <Button disabled={lift.isPending} onClick={() => lift.mutate()}>
            Lift wall
          </Button>{" "}
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      )}
      {lift.error && <ErrorNote error={lift.error} />}
    </li>
  );
}
