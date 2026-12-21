import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";

import { type AgentRunDetail, type Api, call, type Project, send } from "./api/client.ts";
import type { ProjectsSearch } from "./projects-search.ts";

const PAGE_SIZE = 20;

// Every tenant-owned key starts with the tenant ID, so after a tenant switch no screen can
// show data cached for the previous tenant.
export const queryKeys = {
  me: ["me"] as const,
  projects: (tenantId: string) => ["tenant", tenantId, "projects"] as const,
  projectList: (tenantId: string, search: ProjectsSearch) =>
    [...queryKeys.projects(tenantId), "list", search] as const,
  project: (tenantId: string, id: string) =>
    [...queryKeys.projects(tenantId), "detail", id] as const,
  agentRuns: (tenantId: string) => ["tenant", tenantId, "agent-runs"] as const,
  agentRunList: (tenantId: string) => [...queryKeys.agentRuns(tenantId), "list"] as const,
  agentRun: (tenantId: string, id: string) =>
    [...queryKeys.agentRuns(tenantId), "detail", id] as const,
  activity: (tenantId: string) => ["tenant", tenantId, "activity"] as const,
};

export const meQuery = (api: Api) =>
  queryOptions({
    queryKey: queryKeys.me,
    queryFn: () => call(api.GET("/api/v1/me")),
    staleTime: 60_000,
  });

export const projectsQuery = (api: Api, tenantId: string, search: ProjectsSearch) =>
  infiniteQueryOptions({
    queryKey: queryKeys.projectList(tenantId, search),
    queryFn: ({ pageParam }) =>
      call(
        api.GET("/api/v1/projects", {
          params: {
            query:
              pageParam === ""
                ? { ...search, limit: PAGE_SIZE }
                : { ...search, limit: PAGE_SIZE, cursor: pageParam },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    staleTime: 30_000,
  });

export interface VersionedProject {
  readonly project: Project;
  readonly etag: string;
}

export const etagOf = (response: Response): string => {
  const etag = response.headers.get("ETag");

  if (etag === null) {
    throw new Error("The server sent a project without an ETag.");
  }

  return etag;
};

export const projectQuery = (api: Api, tenantId: string, id: string) =>
  queryOptions({
    queryKey: queryKeys.project(tenantId, id),
    queryFn: async (): Promise<VersionedProject> => {
      const { data, response } = await send(
        api.GET("/api/v1/projects/{id}", { params: { path: { id } } }),
      );

      return { project: data, etag: etagOf(response) };
    },
    staleTime: 30_000,
  });

export const agentRunsQuery = (api: Api, tenantId: string) =>
  infiniteQueryOptions({
    queryKey: queryKeys.agentRunList(tenantId),
    queryFn: ({ pageParam }) =>
      call(
        api.GET("/api/v1/agent-runs", {
          params: {
            query:
              pageParam === "" ? { limit: PAGE_SIZE } : { limit: PAGE_SIZE, cursor: pageParam },
          },
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor,
    staleTime: 5_000,
  });

const POLL_MS = 2_000;

// A run moves on in the background worker. The run events stream tells the screen when
// it changed; without the stream the screen polls until the run stops moving.
export const isMoving = (run: AgentRunDetail): boolean =>
  run.status === "queued" || run.status === "running";

export const isFinished = (run: AgentRunDetail): boolean =>
  run.status === "done" || run.status === "failed" || run.status === "canceled";

export const agentRunQuery = (api: Api, tenantId: string, id: string, live = false) =>
  queryOptions({
    queryKey: queryKeys.agentRun(tenantId, id),
    queryFn: () => call(api.GET("/api/v1/agent-runs/{id}", { params: { path: { id } } })),
    refetchInterval: (query) =>
      !live && query.state.data !== undefined && isMoving(query.state.data) ? POLL_MS : false,
  });

const RAIL_SIZE = 10;

export const activityQuery = (api: Api, tenantId: string) =>
  queryOptions({
    queryKey: queryKeys.activity(tenantId),
    queryFn: () => call(api.GET("/api/v1/activity", { params: { query: { limit: RAIL_SIZE } } })),
    staleTime: 10_000,
  });
