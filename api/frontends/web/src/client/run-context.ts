import type { RunContext } from "./api/client.ts";

type View = RunContext["view"];

type Sort = NonNullable<RunContext["sort"]>;

// The screen a run starts from travels in the /agent-runs search, so the start
// form can show it and the person can drop it before the run starts.
export interface RunSearch {
  view?: View;
  q?: string;
  sort?: Sort;
  ids?: string;
}

const VIEWS: readonly View[] = ["projects", "project", "agent_runs", "agent_run"];
const SORTS: readonly Sort[] = ["-created_at", "created_at", "name", "-name"];
const MAX_IDS = 20;
const MAX_QUERY_CHARS = 120;
const ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

type SearchValue = string | number | boolean | null | undefined;

export const parseRunSearch = (search: Readonly<Record<string, SearchValue>>): RunSearch => {
  const view = VIEWS.find((value) => value === String(search["view"]));

  if (view === undefined) {
    return {};
  }

  const parsed: RunSearch = { view };

  const q = Array.from(String(search["q"] ?? "").trim())
    .slice(0, MAX_QUERY_CHARS)
    .join("");

  const sort = SORTS.find((value) => value === String(search["sort"]));

  const ids = String(search["ids"] ?? "")
    .split(",")
    .filter((id) => ID.test(id))
    .slice(0, MAX_IDS);

  if (q !== "") {
    parsed.q = q;
  }

  if (sort !== undefined) {
    parsed.sort = sort;
  }

  if (ids.length > 0) {
    parsed.ids = ids.join(",");
  }

  return parsed;
};

export const toRunContext = (search: RunSearch): RunContext | undefined => {
  if (search.view === undefined) {
    return undefined;
  }

  const context: RunContext = { view: search.view };

  if (search.q !== undefined) {
    context.q = search.q;
  }

  if (search.sort !== undefined) {
    context.sort = search.sort;
  }

  if (search.ids !== undefined) {
    context.selected_ids = search.ids.split(",");
  }

  return context;
};

const VIEW_LABELS: Readonly<Record<View, string>> = {
  projects: "the project list",
  project: "one project",
  agent_runs: "the run list",
  agent_run: "one run",
};

export const describeContext = (context: RunContext): string =>
  context.q === undefined
    ? VIEW_LABELS[context.view]
    : `${VIEW_LABELS[context.view]}, searching "${context.q}"`;
