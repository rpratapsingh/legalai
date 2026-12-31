import { ApiError, core, type Group, type Orphan, type PersonInfo, read, type SignIn } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Deletions, Holds, useDeletions } from "./deletions";
import { ActivityLog } from "./log";
import { OutsideAdmin } from "./outside";
import { ReviewRules } from "./reviewrules";
import { SignInSettings } from "./signin";
import { ModelUsage, UsageWarning } from "./usage";
import { Technical } from "./technical";
import { Walls } from "./walls";
import { called, people, useGroups, usePeople } from "./access";
import { useMe } from "./data";
import { Page } from "./shell";
import { Button, Dot, Eyebrow, Field, Label, ErrorNote, Waiting } from "./ui";

const useOrphans = () =>
  useQuery<Orphan[]>({
    queryKey: ["orphans"],
    queryFn: async () => (await read(core.GET("/v1/matters-without-owner"))).matters,
  });
const taken = (e: unknown) => e instanceof ApiError && e.status === 409;

type Part =
  | "people"
  | "groups"
  | "walls"
  | "orphans"
  | "deletions"
  | "holds"
  | "usage"
  | "technical"
  | "rules"
  | "outside"
  | "signin"
  | "log";

/** Where a firm's admins run the firm. Nothing here opens a matter. */
export function ControlCenter() {
  const me = useMe();
  const [part, setPart] = useState<Part>("people");
  if (!me.data?.isAdmin) return <Page>{me.data && <ErrorNote error={new ApiError(404)} />}</Page>;
  return <Admin part={part} onPart={setPart} myId={me.data.id} firm={me.data.firm} />;
}

function Admin({ part, onPart, myId, firm }: { part: Part; onPart: (p: Part) => void; myId: string; firm: string }) {
  const orphans = useOrphans();
  const requests = useDeletions().data?.deletions.filter((d) => d.state === "asked" && !d.mine).length ?? 0;
  const waits: Partial<Record<Part, number>> = { orphans: orphans.data?.length, deletions: requests };
  return (
    <Page>
      <h1 className="m-0 text-2xl font-semibold tracking-tight">Control center</h1>
      <p className="mt-1 mb-5 text-soft">{firm}. Admins manage people here and cannot read matters.</p>
      {part !== "usage" && <UsageWarning onOpen={() => onPart("usage")} />}
      <div
        role="group"
        aria-label="What to manage"
        className="mb-6 flex flex-wrap gap-x-4 gap-y-2 border-b border-line"
      >
        {(
          [
            ["people", "People"],
            ["groups", "Groups"],
            ["walls", "Ethical walls"],
            ["orphans", "Without an owner"],
            ["deletions", "Deletion"],
            ["holds", "Legal holds"],
            ["usage", "Usage"],
            ["technical", "Technical"],
            ["rules", "Review rules"],
            ["outside", "Outside searches"],
            ["signin", "Sign-in"],
            ["log", "Activity"],
          ] as const
        ).map(([k, name]) => (
          <button
            key={k}
            type="button"
            aria-pressed={part === k}
            onClick={() => onPart(k)}
            className={`-mb-px flex cursor-pointer items-center gap-1.5 border-0 border-b-2 bg-transparent px-0 pb-2 ${part === k ? "border-b-accent font-medium text-ink" : "border-b-transparent text-soft hover:text-ink"}`}
          >
            {name}
            {!!waits[k] && <Dot>{`${waits[k]} waiting`}</Dot>}
          </button>
        ))}
      </div>
      {part === "people" ? (
        <PeopleList myId={myId} />
      ) : part === "groups" ? (
        <Groups myId={myId} />
      ) : part === "walls" ? (
        <Walls myId={myId} />
      ) : part === "log" ? (
        <ActivityLog />
      ) : part === "deletions" ? (
        <Deletions />
      ) : part === "holds" ? (
        <Holds />
      ) : part === "usage" ? (
        <ModelUsage />
      ) : part === "technical" ? (
        <Technical />
      ) : part === "rules" ? (
        <ReviewRules />
      ) : part === "outside" ? (
        <OutsideAdmin />
      ) : part === "signin" ? (
        <SignInSettings />
      ) : (
        <Orphans myId={myId} list={orphans} />
      )}
    </Page>
  );
}

function PeopleList({ myId }: { myId: string }) {
  const cache = useQueryClient();
  const all = usePeople();
  const id = useRef(crypto.randomUUID()); // the same person, however often it is sent
  const [email, setEmail] = useState("");
  const [name, setName] = useState("");
  const signIn = useQuery<SignIn>({ queryKey: ["sign-in"], queryFn: () => read(core.GET("/v1/sign-in")) }).data;
  const invites = !!signIn?.password && signIn.invitations;
  const settle = () =>
    Promise.all(["people", "orphans", "groups"].map((k) => cache.invalidateQueries({ queryKey: [k] })));
  const add = useMutation({
    mutationFn: () =>
      read(core.POST("/v1/people", { body: { id: id.current, email, name: name.trim(), isAdmin: false } })),
    onSuccess: () => {
      id.current = crypto.randomUUID();
      setEmail("");
      setName("");
      return settle();
    },
  });
  return (
    <>
      <form
        className="mb-5 grid gap-3 rounded border border-line p-4 md:grid-cols-[1fr_1fr_auto] md:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          add.mutate();
        }}
      >
        <Field
          label="Work email"
          type="email"
          required
          maxLength={254}
          value={email}
          onChange={(e) => setEmail(e.target.value)}
        />
        <Field label="Name" maxLength={100} value={name} onChange={(e) => setName(e.target.value)} />
        <Button type="submit" disabled={!email.trim() || add.isPending}>
          Add person
        </Button>
        <p className="m-0 text-[13px] text-soft md:col-span-3">
          {invites
            ? "After adding someone, send them an invitation. It lets them choose a password."
            : signIn?.password
              ? "They sign in with a password, or with Microsoft or Google if your firm uses those."
              : "They sign in the way your firm does."}{" "}
          A new person sees no matter until its owner adds them.
        </p>
      </form>
      {add.error &&
        (taken(add.error) ? (
          <p role="alert" className="text-[13px] text-warn">
            That address cannot be added. It is already in use.
          </p>
        ) : (
          <ErrorNote error={add.error} />
        ))}
      {all.isPending && <Waiting>Loading people…</Waiting>}
      {all.error && <ErrorNote error={all.error} retry={() => void all.refetch()} />}
      <ul className="m-0 list-none border-b border-line p-0">
        {all.data?.map((p) => (
          <PersonLine key={p.id} person={p} mine={p.id === myId} invites={invites} onDone={settle} />
        ))}
      </ul>
    </>
  );
}

function PersonLine({
  person: p,
  mine,
  invites,
  onDone,
}: {
  person: PersonInfo;
  mine: boolean;
  invites: boolean;
  onDone: () => Promise<unknown>;
}) {
  const [sure, setSure] = useState(false);
  const save = useMutation({
    mutationFn: (to: Partial<PersonInfo>) =>
      read(
        core.PUT("/v1/people/{personId}", {
          params: { path: { personId: p.id } },
          body: { name: p.name, isAdmin: p.isAdmin, active: p.active, ...to },
        }),
      ),
    onSuccess: () => {
      setSure(false);
      return onDone();
    },
  });
  const approver = useMutation({
    mutationFn: () =>
      read(
        core.PUT("/v1/people/{personId}/approver", {
          params: { path: { personId: p.id } },
          body: { approver: !p.isLibraryApprover },
        }),
      ),
    onSuccess: onDone,
  });
  const invite = useMutation({
    mutationFn: async (startOver: boolean) => {
      try {
        await read(
          core.POST("/v1/people/{personId}/invitation", { params: { path: { personId: p.id } }, body: { startOver } }),
        );
        return "sent";
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) return "has one";
        throw e;
      }
    },
  });
  return (
    <li className={`border-t border-line py-2.5 ${p.active ? "" : "text-soft"}`}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span className="min-w-0">
          <span className="flex items-center gap-2">
            <span className="truncate font-medium">{called(p)}</span>
            {mine && <span className="text-[13px] text-soft">You</span>}
            {p.isAdmin && <Label look="open">Admin</Label>}
            {p.isLibraryApprover && <Label>Library approver</Label>}
            {!p.active && <Label>Deactivated</Label>}
            {p.synced && <Label>From your directory</Label>}
          </span>
          {p.name && <span className="block truncate text-[13px] text-soft">{p.email}</span>}
        </span>
        <span className="flex flex-wrap gap-2">
          {p.active ? (
            <>
              {invites && (
                <Button
                  quiet
                  disabled={invite.isPending}
                  aria-label={`Send ${called(p)} an invitation`}
                  onClick={() => invite.mutate(false)}
                >
                  Send invitation
                </Button>
              )}
              <Button
                quiet
                disabled={approver.isPending}
                aria-label={`${p.isLibraryApprover ? "Remove" : "Make"} ${called(p)} ${p.isLibraryApprover ? "as" : "a"} library approver`}
                onClick={() => approver.mutate()}
              >
                {p.isLibraryApprover ? "Remove as approver" : "Make library approver"}
              </Button>
              <Button quiet disabled={save.isPending} onClick={() => save.mutate({ isAdmin: !p.isAdmin })}>
                {p.isAdmin ? "Remove as admin" : "Make admin"}
              </Button>
              {!sure && (
                <Button quiet onClick={() => setSure(true)}>
                  Deactivate
                </Button>
              )}
            </>
          ) : (
            <Button quiet disabled={save.isPending} onClick={() => save.mutate({ active: true, isAdmin: false })}>
              Activate again
            </Button>
          )}
        </span>
      </div>
      {sure && (
        <div
          role="alertdialog"
          aria-label={`Deactivate ${called(p)}?`}
          className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]"
        >
          <p className="m-0 mb-2">
            {called(p)} is signed out everywhere at once, and work running for them stops. Their matters stay. Any that
            lose their only owner are listed under “Without an owner”.
          </p>
          <Button disabled={save.isPending} onClick={() => save.mutate({ active: false })}>
            Deactivate
          </Button>{" "}
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      )}
      {invite.data === "sent" && (
        <p role="status" className="m-0 mt-1 text-[13px] text-soft">
          An email with a first password is on its way to {p.email}.
        </p>
      )}
      {invite.data === "has one" && (
        <div
          role="alertdialog"
          aria-label={`${called(p)} has a password`}
          className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]"
        >
          <p className="m-0 mb-2">
            {called(p)} has chosen a password already. If it is forgotten, “Forgot your password?” on the sign-in page
            helps. After a lost phone, start over: the old password and app stop working.
          </p>
          <Button onClick={() => invite.mutate(true)}>Start over</Button>{" "}
          <Button quiet onClick={() => invite.reset()}>
            Leave it
          </Button>
        </div>
      )}
      {invite.error && (
        <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
          The invitation could not be sent. Try again.
        </p>
      )}
      {save.error &&
        (save.error instanceof ApiError && save.error.status === 400 ? (
          <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
            Your firm needs at least one admin. Make someone else an admin first.
          </p>
        ) : (
          <ErrorNote error={save.error} />
        ))}
    </li>
  );
}

function Groups({ myId }: { myId: string }) {
  const cache = useQueryClient();
  const groups = useGroups(),
    all = usePeople();
  const id = useRef(crypto.randomUUID());
  const [name, setName] = useState("");
  const settle = () => cache.invalidateQueries({ queryKey: ["groups"] });
  const add = useMutation({
    mutationFn: () =>
      read(
        core.PUT("/v1/groups/{groupId}", { params: { path: { groupId: id.current } }, body: { name: name.trim() } }),
      ),
    onSuccess: () => {
      id.current = crypto.randomUUID();
      setName("");
      return settle();
    },
  });
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        A group can be put on a matter like a person. Whoever joins the group later can then open that matter too.
        Another admin changes the groups you are in yourself.
      </p>
      <form
        className="mb-5 flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          add.mutate();
        }}
      >
        <div className="flex-1">
          <Field
            label="New group"
            maxLength={100}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="For example: Tax team"
          />
        </div>
        <Button type="submit" disabled={!name.trim() || add.isPending}>
          Add group
        </Button>
      </form>
      {add.error &&
        (taken(add.error) ? (
          <p role="alert" className="text-[13px] text-warn">
            There is already a group with that name.
          </p>
        ) : (
          <ErrorNote error={add.error} />
        ))}
      {groups.isPending && <Waiting>Loading groups…</Waiting>}
      {groups.error && <ErrorNote error={groups.error} retry={() => void groups.refetch()} />}
      {groups.data?.length === 0 && <p className="text-soft">No groups yet.</p>}
      <ul className="m-0 list-none p-0">
        {groups.data?.map((g) => (
          <GroupLine key={g.id} myId={myId} group={g} all={all.data ?? []} onDone={settle} />
        ))}
      </ul>
    </>
  );
}

function GroupLine({
  group: g,
  myId,
  all,
  onDone,
}: {
  group: Group;
  myId: string;
  all: PersonInfo[];
  onDone: () => Promise<unknown>;
}) {
  const [sure, setSure] = useState(false);
  const params = (personId: string) => ({ params: { path: { groupId: g.id, personId } } });
  const move = useMutation({
    mutationFn: ({ personId, into }: { personId: string; into: boolean }) =>
      into
        ? read(core.PUT("/v1/groups/{groupId}/members/{personId}", params(personId)))
        : read(core.DELETE("/v1/groups/{groupId}/members/{personId}", params(personId))),
    onSuccess: onDone,
  });
  const remove = useMutation({
    mutationFn: () => read(core.DELETE("/v1/groups/{groupId}", { params: { path: { groupId: g.id } } })),
    onSuccess: onDone,
  });
  const inside = all.filter((p) => g.members.includes(p.id)),
    free = all.filter((p) => p.active && p.id !== myId && !g.members.includes(p.id));
  const mine = g.members.includes(myId);
  return (
    <li className="border-t border-line py-3">
      <div className="flex items-center justify-between gap-3">
        <span className="font-medium">
          {g.name}{" "}
          <span className="text-[13px] font-normal text-soft">
            {people(g.members.length)}
            {g.synced && ", kept by your directory"}
          </span>
        </span>
        {!sure && !mine && !g.synced && (
          <Button quiet aria-label={`Delete ${g.name}`} onClick={() => setSure(true)}>
            Delete
          </Button>
        )}
      </div>
      {sure && (
        <div
          role="alertdialog"
          aria-label={`Delete ${g.name}?`}
          className="mt-2 rounded bg-side px-3 py-2.5 text-[13px]"
        >
          <p className="m-0 mb-2">People lose every matter they could open only through this group.</p>
          <Button disabled={remove.isPending} onClick={() => remove.mutate()}>
            Delete group
          </Button>{" "}
          <Button quiet onClick={() => setSure(false)}>
            Cancel
          </Button>
        </div>
      )}
      <div className="mt-2 flex flex-wrap items-center gap-2 text-[13px]">
        {inside.map((p) => (
          <span key={p.id} className="inline-flex items-center gap-1 rounded bg-side py-1 pr-1 pl-2">
            {called(p)}
            {p.id !== myId && !g.synced && (
              <button
                type="button"
                aria-label={`Take ${called(p)} out of ${g.name}`}
                disabled={move.isPending}
                onClick={() => move.mutate({ personId: p.id, into: false })}
                className="cursor-pointer border-0 bg-transparent px-1 text-soft hover:text-ink"
              >
                ×
              </button>
            )}
          </span>
        ))}
        {free.length > 0 && !g.synced && (
          <select
            aria-label={`Add someone to ${g.name}`}
            value=""
            disabled={move.isPending}
            onChange={(e) => e.target.value && move.mutate({ personId: e.target.value, into: true })}
            className="rounded border border-line bg-page px-2 py-1 text-soft"
          >
            <option value="">Add someone…</option>
            {free.map((p) => (
              <option key={p.id} value={p.id}>
                {called(p)}
              </option>
            ))}
          </select>
        )}
      </div>
      {move.error && <ErrorNote error={move.error} />}
      {remove.error &&
        (remove.error instanceof ApiError && remove.error.status === 400 ? (
          <p role="alert" className="m-0 mt-1 text-[13px] text-warn">
            This group cannot be deleted while an ethical wall uses it.
          </p>
        ) : (
          <ErrorNote error={remove.error} />
        ))}
    </li>
  );
}

function Orphans({ myId, list }: { myId: string; list: ReturnType<typeof useOrphans> }) {
  const cache = useQueryClient();
  const all = usePeople();
  const give = useMutation({
    mutationFn: ({ matterId, personId }: { matterId: string; personId: string }) =>
      read(core.POST("/v1/matters-without-owner/{matterId}", { params: { path: { matterId } }, body: { personId } })),
    onSuccess: () => cache.invalidateQueries({ queryKey: ["orphans"] }),
  });
  const others = (all.data ?? []).filter((p) => p.active && p.id !== myId);
  return (
    <>
      <p className="mt-0 mb-4 text-soft">
        Nobody can manage these matters, for example because their owner left. Name a new owner. You cannot choose
        yourself.
      </p>
      {list.isPending && <Waiting>Loading matters…</Waiting>}
      {list.error && <ErrorNote error={list.error} retry={() => void list.refetch()} />}
      {give.error && (
        <p role="alert" className="text-[13px] text-warn">
          That person cannot become the owner of this matter. Choose someone else.
        </p>
      )}
      {list.data?.length === 0 && <p>Every matter has an owner.</p>}
      {!!list.data?.length && (
        <>
          <Eyebrow className="mb-1">Matters</Eyebrow>
          <ul className="m-0 list-none border-b border-line p-0">
            {list.data.map((m) => (
              <li key={m.id} className="flex flex-wrap items-center justify-between gap-3 border-t border-line py-2.5">
                <span>
                  <span className="block font-medium">{m.name}</span>
                  <span className="text-[13px] text-soft">{m.clientName}</span>
                </span>
                <select
                  aria-label={`New owner of ${m.name}`}
                  value=""
                  disabled={give.isPending}
                  onChange={(e) => e.target.value && give.mutate({ matterId: m.id, personId: e.target.value })}
                  className="rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink"
                >
                  <option value="">Choose an owner…</option>
                  {others.map((p) => (
                    <option key={p.id} value={p.id}>
                      {called(p)}
                    </option>
                  ))}
                </select>
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}
