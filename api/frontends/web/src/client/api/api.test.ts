import { describe, expect, test } from "vite-plus/test";

import { call, createApi, type Problem } from "./client.ts";
import { formErrors } from "./problem.ts";

const ORIGIN = "http://app.test";

const TRACEPARENT = /^00-[\da-f]{32}-[\da-f]{16}-01$/u;

const serve = (response: Response) => {
  const requests: Request[] = [];

  const api = createApi(ORIGIN, async (input, init) => {
    requests.push(new Request(input, init));

    return response.clone();
  });

  return { api, requests };
};

const problem = (body: Problem) =>
  new Response(JSON.stringify(body), {
    status: body.status,
    headers: { "content-type": "application/problem+json" },
  });

const createError = async (response: Response): Promise<Error> => {
  const { api } = serve(response);

  try {
    await call(
      api.POST("/api/v1/projects", {
        params: { header: { "Idempotency-Key": "k" } },
        body: { name: "x" },
      }),
    );
  } catch (error) {
    if (error instanceof Error) {
      return error;
    }
  }

  throw new Error("expected the request to fail");
};

describe("requests", () => {
  test("writes carry the CSRF header that the server requires on session requests", async () => {
    const { api, requests } = serve(new Response(null, { status: 204 }));

    await api.DELETE("/api/v1/projects/{id}", { params: { path: { id: "p1" } } });
    await api.GET("/api/v1/me");

    expect(requests.map((request) => request.headers.get("X-CSRF-Protection"))).toEqual([
      "1",
      null,
    ]);
    expect(requests.map((request) => request.headers.get("traceparent"))).toEqual([
      expect.stringMatching(TRACEPARENT),
      expect.stringMatching(TRACEPARENT),
    ]);
  });
});

describe("formErrors", () => {
  test("puts each server field error on its own input", async () => {
    const error = await createError(
      problem({
        type: "about:blank",
        title: "Bad Request",
        status: 400,
        code: "invalid_argument",
        errors: [
          { field: "name", message: "must not be empty" },
          { field: "description", message: "must be at most 2000 characters" },
        ],
      }),
    );

    expect(formErrors(error, ["name", "description"])).toEqual({
      fields: { name: "must not be empty", description: "must be at most 2000 characters" },
      form: undefined,
    });
  });

  test("shows an error for a field the form does not have at form level", async () => {
    const error = await createError(
      problem({
        type: "about:blank",
        title: "Bad Request",
        status: 400,
        code: "invalid_argument",
        errors: [{ field: "nme", message: "unknown field" }],
      }),
    );

    expect(formErrors(error, ["name"])).toEqual({ fields: {}, form: "nme: unknown field" });
  });

  test("shows the detail of a problem without field errors", async () => {
    const error = await createError(
      problem({
        type: "about:blank",
        title: "Too Many Requests",
        status: 429,
        code: "rate_limited",
        detail: "Slow down.",
      }),
    );

    expect(formErrors(error, ["name"]).form).toBe("Slow down.");
  });

  test("does not read an HTML error page from a proxy as a problem", async () => {
    const error = await createError(
      new Response("<html>Bad gateway</html>", {
        status: 502,
        headers: { "content-type": "text/html" },
      }),
    );

    expect(formErrors(error, ["name"])).toEqual({
      fields: {},
      form: "Something went wrong on our side. Try again in a minute.",
    });
  });
});
