import { describe, expect, test } from "vite-plus/test";

import { parseProjectsSearch } from "./projects-search.ts";

describe("parseProjectsSearch", () => {
  test("drops a sort value the server does not accept", () => {
    expect(parseProjectsSearch({ sort: "owner_id; drop table" })).toEqual({});
  });

  test("keeps a numeric search from the URL as text", () => {
    expect(parseProjectsSearch({ q: 123 })).toEqual({ q: "123" });
  });

  test("cuts a long multi-byte search to 120 characters, not 120 bytes or UTF-16 units", () => {
    expect(parseProjectsSearch({ q: "я".repeat(130) })).toEqual({ q: "я".repeat(120) });
    expect(parseProjectsSearch({ q: "😀".repeat(130) })).toEqual({ q: "😀".repeat(120) });
  });
});
