import type { ProjectSort } from "./api/client.ts";

export interface ProjectsSearch {
  sort?: ProjectSort;
  q?: string;
}

export const DEFAULT_SORT: ProjectSort = "-created_at";

const SORTS: readonly ProjectSort[] = ["-created_at", "created_at", "name", "-name"];

// The server counts characters (code points), and so does Array.from. String
// length counts UTF-16 units and would cut an emoji in half.
const MAX_QUERY_CHARS = 120;

const clip = (text: string): string =>
  Array.from(text).slice(0, MAX_QUERY_CHARS).join("").trimEnd();

// The router JSON-parses search values, so ?q=123 arrives as a number.
type SearchValue = string | number | boolean | null | undefined;

export const parseProjectsSearch = (
  search: Readonly<Record<string, SearchValue>>,
): ProjectsSearch => {
  const parsed: ProjectsSearch = {};
  const sort = SORTS.find((value) => value === String(search["sort"]));

  if (sort !== undefined && sort !== DEFAULT_SORT) {
    parsed.sort = sort;
  }

  const raw = search["q"];
  const q = raw === undefined || raw === null ? "" : clip(String(raw).trim());

  if (q !== "") {
    parsed.q = q;
  }

  return parsed;
};
