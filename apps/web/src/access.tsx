import { type Access, core, type Group, type PersonInfo, type Project, read, type Role } from "@legalai/api-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { DeleteMatter } from "./deletions";
import { Button, Eyebrow, Label, Problem, Waiting } from "./ui";

export const usePeople = () =>
  useQuery<PersonInfo[]>({ queryKey: ["people"], queryFn: async () => (await read(core.GET("/v1/people"))).people });
export const useGroups = () =>
  useQuery<Group[]>({ queryKey: ["groups"], queryFn: async () => (await read(core.GET("/v1/groups"))).groups });
/** A person's name, or the address when no name was given. */
export const called = (p: { name: string; email: string }) => p.name || p.email;
export const people = (n: number) => `${n} ${n === 1 ? "person" : "people"}`;

const roles: Record<Role, { name: string; can: string }> = {
  owner: { name: "Owner", can: "Can do everything, and decides who is on the matter" },
  editor: { name: "Editor", can: "Can ask, upload and change things" },
  viewer: { name: "Viewer", can: "Can only look" },
};
const RoleSelect = ({
  label,
  value,
  onChange,
  disabled,
}: {
  label: string;
  value: Role;
  onChange: (r: Role) => void;
  disabled?: boolean;
}) => (
  <select
    aria-label={label}
    title={roles[value].can}
    disabled={disabled}
    value={value}
    onChange={(e) => onChange(e.target.value as Role)}
    className="rounded border border-line bg-page px-2 py-1.5 text-[13px] text-ink"
  >
    {(Object.keys(roles) as Role[]).map((r) => (
      <option key={r} value={r}>
        {roles[r].name}
      </option>
    ))}
  </select>
);

type Change = { kind: "person" | "group"; id: string; role: Role | null };

/** Who is on a matter. Everyone on it sees this, and an owner decides. */
export function MatterPeople({ project }: { project: Project }) {
  const cache = useQueryClient();
  const owner = project.role === "owner",
    projectId = project.id;
  const access = useQuery<Access>({
    queryKey: ["access", projectId],
    queryFn: () => read(core.GET("/v1/projects/{projectId}/access", { params: { path: { projectId } } })),
  });
  const colleagues = usePeople(),
    groups = useGroups();
  const [pick, setPick] = useState("");
  const [role, setRole] = useState<Role>("editor");
  const change = useMutation({
    mutationFn: async ({ kind, id, role: to }: Change) => {
      const person = { params: { path: { projectId, userId: id } } },
        group = { params: { path: { projectId, groupId: id } } };
      if (kind === "person")
        await (to
          ? read(core.PUT("/v1/projects/{projectId}/members/{userId}", { ...person, body: { role: to } }))
          : read(core.DELETE("/v1/projects/{projectId}/members/{userId}", person)));
      else
        await (to
          ? read(core.PUT("/v1/projects/{projectId}/groups/{groupId}", { ...group, body: { role: to } }))
          : read(core.DELETE("/v1/projects/{projectId}/groups/{groupId}", group)));
    },
    onSuccess: () => {
      setPick("");
      return Promise.all(["access", "project", "projects"].map((k) => cache.invalidateQueries({ queryKey: [k] })));
    },
  });
  const on = access.data;
  const free = (colleagues.data ?? []).filter((p) => !on?.people.some((x) => x.id === p.id)),
    freeGroups = (groups.data ?? []).filter((g) => !on?.groups.some((x) => x.id === g.id));
  const line = (kind: Change["kind"], x: { id: string; role: Role }, name: string, about: string, out = "") => (
    <li key={x.id} className="flex flex-wrap items-center justify-between gap-3 border-t border-line py-2.5">
      <span className="min-w-0">
        <span className="block truncate font-medium">{name}</span>
        <span className="block truncate text-[13px] text-soft">{about}</span>
        {out && <span className="block text-[13px] text-warn">{out}</span>}
      </span>
      {owner ? (
        <span className="flex items-center gap-2">
          <RoleSelect
            label={`Role of ${name}`}
            value={x.role}
            disabled={change.isPending}
            onChange={(to) => change.mutate({ kind, id: x.id, role: to })}
          />
          <Button
            quiet
            disabled={change.isPending}
            aria-label={`Remove ${name}`}
            onClick={() => change.mutate({ kind, id: x.id, role: null })}
          >
            Remove
          </Button>
        </span>
      ) : (
        <Label>{roles[x.role].name}</Label>
      )}
    </li>
  );
  return (
    <>
      <h2 className="m-0 text-base font-semibold">People</h2>
      <p className="m-0 mt-1 mb-5 text-sm text-soft">
        Only these people can open this matter. Your firm's admins cannot, unless they are listed here.
      </p>
      {access.isPending && <Waiting>Loading people…</Waiting>}
      {access.error && <Problem error={access.error} retry={() => void access.refetch()} />}
      {owner && on && (
        <form
          className="mb-5 flex flex-wrap items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            const [kind, id] = pick.split(":") as [Change["kind"], string];
            change.mutate({ kind, id, role });
          }}
        >
          <label className="block min-w-[240px] flex-1 text-[13px] text-soft">
            Add a colleague or a group
            <select
              value={pick}
              onChange={(e) => setPick(e.target.value)}
              className="mt-1 block w-full rounded border border-line bg-page px-2 py-2 text-sm text-ink"
            >
              <option value="">Choose…</option>
              {free.length > 0 && (
                <optgroup label="People">
                  {free.map((p) => (
                    <option key={p.id} value={`person:${p.id}`}>
                      {p.name ? `${p.name}, ${p.email}` : p.email}
                    </option>
                  ))}
                </optgroup>
              )}
              {freeGroups.length > 0 && (
                <optgroup label="Groups">
                  {freeGroups.map((g) => (
                    <option key={g.id} value={`group:${g.id}`}>
                      {g.name}, {people(g.members.length)}
                    </option>
                  ))}
                </optgroup>
              )}
            </select>
          </label>
          <RoleSelect label="Role" value={role} onChange={setRole} />
          <Button type="submit" disabled={!pick || change.isPending}>
            Add
          </Button>
          <p className="m-0 w-full text-[13px] text-soft">{roles[role].can}.</p>
        </form>
      )}
      {change.error && <Problem error={change.error} />}
      {change.error && <p className="m-0 mb-3 text-[13px] text-soft">A matter always keeps at least one owner.</p>}
      {on && on.groups.length > 0 && (
        <section className="mb-5">
          <Eyebrow className="mb-1">Groups</Eyebrow>
          <ul className="m-0 list-none p-0">
            {on.groups.map((g) =>
              line(
                "group",
                g,
                g.name,
                people(g.members),
                g.keptOut ? `${people(g.keptOut)} in this group cannot open this matter. Ask a firm admin.` : "",
              ),
            )}
          </ul>
        </section>
      )}
      {on && (
        <section>
          <Eyebrow className="mb-1">People</Eyebrow>
          <ul className="m-0 list-none p-0">
            {on.people.map((p) =>
              line(
                "person",
                p,
                called(p),
                p.name ? p.email : "",
                p.keptOut ? "Cannot open this matter. Ask a firm admin." : "",
              ),
            )}
          </ul>
        </section>
      )}
      {owner && <DeleteMatter project={project} />}
    </>
  );
}
