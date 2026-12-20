import { agents, type Client, core, type Me, type Project, read, research, type Run, type ThreadSummary } from "@legalai/api-client";
import { useQuery } from "@tanstack/react-query";

export const useMe = () => useQuery<Me>({ queryKey: ["me"], queryFn: () => read(core.GET("/v1/me")) });
export const useClients = () => useQuery<Client[]>({ queryKey: ["clients"], queryFn: async () => (await read(core.GET("/v1/clients"))).clients });
export const useProjects = () => useQuery<Project[]>({ queryKey: ["projects"], queryFn: async () => (await read(core.GET("/v1/projects"))).projects });
export const useThreads = (projectId: string) => useQuery<ThreadSummary[]>({ queryKey: ["threads", projectId], queryFn: async () => (await read(research.GET("/v1/projects/{projectId}/threads", { params: { path: { projectId } } }))).threads });
/** Plans that need this person's decision, in any matter. */
export const useWaiting = () => useQuery<Run[]>({ queryKey: ["waiting"], queryFn: async () => (await read(agents.GET("/v1/waiting"))).runs });
export const canEdit = (p: Project) => p.role !== "viewer" && p.status === "active";

/** The newest, and always the open one. IDs start with the time they were made, so
 *  they sort by age. */
export function recent<T extends { id: string }>(all: T[], openId?: string, most = 6): T[] {
  const newest = [...all].sort((a, b) => b.id.localeCompare(a.id));
  const top = newest.slice(0, most), open = newest.find((x) => x.id === openId);
  return !open || top.includes(open) ? top : [open, ...top.slice(0, most - 1)];
}
