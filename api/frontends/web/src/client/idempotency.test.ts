import { expect, test } from "vite-plus/test";

import { nextAttempt } from "./idempotency.ts";

test("a retry of the same input reuses the key, so a lost response cannot create a duplicate", () => {
  const first = nextAttempt(null, '{"name":"Atlas"}');

  expect(nextAttempt(first, '{"name":"Atlas"}').key).toBe(first.key);
});

test("changed input gets a new key, so the server does not reject it as a reused key", () => {
  const first = nextAttempt(null, '{"name":"Atlas"}');

  expect(nextAttempt(first, '{"name":"Atlas 2"}').key).not.toBe(first.key);
});
