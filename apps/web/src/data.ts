import {
  agents,
  ApiError,
  type Client,
  core,
  type ListedThread,
  type Me,
  type Matter,
  type MatterFile,
  read,
  research,
  type Task,
  type ThreadSummary,
  type SkillList,
  type WaitingList,
  type WorkItem,
} from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";

/** A refusal, such as lost access, does not change by asking again, so polling
 *  stops on it. A 429 or a server that is restarting is worth asking again. */
export const gone = (error: unknown) =>
  error instanceof ApiError && error.status >= 400 && error.status < 500 && error.status !== 429;

export const useMe = () => useQuery<Me>({ queryKey: ["me"], queryFn: () => read(core.GET("/v1/me")) });
export const useClients = () =>
  useQuery<Client[]>({ queryKey: ["clients"], queryFn: async () => (await read(core.GET("/v1/clients"))).clients });
export const useMatters = (wanted = true) =>
  useQuery<Matter[]>({
    enabled: wanted,
    queryKey: ["matters"],
    queryFn: async () => (await read(core.GET("/v1/matters"))).matters,
  });
/** The files of a matter, asked for only when they are needed. */
export const useMatterFiles = (matterId: string, wanted = true) =>
  useQuery<MatterFile[]>({
    queryKey: ["files", matterId],
    enabled: wanted,
    queryFn: async () =>
      (await read(core.GET("/v1/matters/{matterId}/files", { params: { path: { matterId } } }))).files,
  });
export const useThreads = (matterId: string, wanted = true) =>
  useQuery<ThreadSummary[]>({
    enabled: wanted,
    queryKey: ["threads", matterId],
    queryFn: async () =>
      (await read(research.GET("/v1/matters/{matterId}/threads", { params: { path: { matterId } } }))).threads,
  });
/** This person's skills, and those the firm approved. */
export const useSkills = (wanted = true) =>
  useQuery<SkillList>({ queryKey: ["skills"], enabled: wanted, queryFn: () => read(core.GET("/v1/skills")) });
/** The threads this person asked in or pinned, pinned ones first. */
export const useMyThreads = () =>
  useQuery<ListedThread[]>({
    queryKey: ["my-threads"],
    queryFn: async () => (await read(research.GET("/v1/threads"))).threads,
  });
/** Plans and questions that need this person, in any matter, and what has finished
 *  since. Asked again each minute, while the page is in front. */
export const useWaiting = () =>
  useQuery<WaitingList>({
    queryKey: ["waiting"],
    queryFn: () => read(agents.GET("/v1/waiting")),
    refetchInterval: (q) => (gone(q.state.error) ? false : 60_000),
  });
export const waitsIn = (w: WaitingList | undefined, matterId: string) => ({
  dates: w?.chronologyRuns?.some((r) => r.matterId === matterId) ?? false,
  threads: w?.tasks?.some((t) => t.matterId === matterId) ?? false,
});
export const useWork = (matterId: string) =>
  useQuery<WorkItem[]>({
    queryKey: ["work", matterId],
    queryFn: async () =>
      (await read(agents.GET("/v1/matters/{matterId}/work", { params: { path: { matterId } } }))).work,
    refetchInterval: (q) => (!gone(q.state.error) && q.state.data?.some((w) => w.status === "working") ? 3000 : false),
  });
export const useTasks = (matterId: string, threadId: string) =>
  useQuery<Task[]>({
    queryKey: ["tasks", threadId],
    queryFn: async () =>
      (
        await read(
          agents.GET("/v1/matters/{matterId}/threads/{threadId}/tasks", {
            params: { path: { matterId, threadId } },
          }),
        )
      ).tasks,
  });
export const canEdit = (p: Matter) => p.role !== "viewer" && p.status === "active";

/** The newest, and always the open one. IDs start with the time they were made, so
 *  they sort by age. */
export function recent<T extends { id: string }>(all: T[], openId?: string, most = 6): T[] {
  const newest = [...all].sort((a, b) => b.id.localeCompare(a.id));
  const top = newest.slice(0, most),
    open = newest.find((x) => x.id === openId);
  return !open || top.includes(open) ? top : [open, ...top.slice(0, most - 1)];
}
