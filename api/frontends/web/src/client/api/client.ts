import createClient, { type Middleware } from "openapi-fetch";

import { traceparent } from "../telemetry.ts";
import type { components, paths } from "./schema.d.ts";

export type Problem = components["schemas"]["Problem"];

export type Project = components["schemas"]["Project"];

export type Me = components["schemas"]["Me"];

export type AgentRun = components["schemas"]["AgentRun"];

export type AgentRunDetail = components["schemas"]["AgentRunDetail"];

export type AgentName = components["schemas"]["NewAgentRun"]["agent"];

export type RunContext = components["schemas"]["AgentRunContext"];

export type Activity = components["schemas"]["Activity"];

export type ProjectSort = NonNullable<
  NonNullable<paths["/api/v1/projects"]["get"]["parameters"]["query"]>["sort"]
>;

const SAFE_METHODS = new Set(["GET", "HEAD", "OPTIONS"]);

const requestHeaders: Middleware = {
  onRequest: ({ request }) => {
    request.headers.set("traceparent", traceparent());

    if (!SAFE_METHODS.has(request.method)) {
      request.headers.set("X-CSRF-Protection", "1");
    }

    return request;
  },
};

export const createApi = (baseUrl = "", fetcher: typeof fetch = globalThis.fetch) => {
  const client = createClient<paths>({ baseUrl, credentials: "same-origin", fetch: fetcher });

  client.use(requestHeaders);

  return client;
};

export type Api = ReturnType<typeof createApi>;

export class ApiError extends Error {
  override readonly name = "ApiError";
  readonly status: number;
  readonly problem: Problem | null;

  constructor(status: number, problem: Problem | null) {
    super(problem?.detail ?? problem?.title ?? `Request failed with HTTP ${status}`);
    this.status = status;
    this.problem = problem;
  }
}

export const isApiError = (error: Error, status?: number): error is ApiError =>
  error instanceof ApiError && (status === undefined || error.status === status);

type Outcome<D> =
  | { data: D; error?: never; response: Response }
  | { data?: never; error: Problem; response: Response };

const PROBLEM_JSON = "application/problem+json";

// A proxy or load balancer can answer with an HTML error page. Only a problem+json body
// comes from the Go server.
const problemIn = (response: Response, body: Problem | undefined): Problem | null =>
  body !== undefined && response.headers.get("content-type")?.startsWith(PROBLEM_JSON) === true
    ? body
    : null;

export const send = async <D>(
  pending: Promise<Outcome<D>>,
): Promise<{ data: D; response: Response }> => {
  const outcome = await pending;

  if (!outcome.response.ok || outcome.error !== undefined) {
    throw new ApiError(outcome.response.status, problemIn(outcome.response, outcome.error));
  }

  return { data: outcome.data, response: outcome.response };
};

export const call = async <D>(pending: Promise<Outcome<D>>): Promise<D> =>
  (await send(pending)).data;
