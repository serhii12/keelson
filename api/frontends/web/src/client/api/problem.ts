import { ApiError } from "./client.ts";

export interface FormErrors<F extends string> {
  readonly fields: Partial<Record<F, string>>;
  readonly form: string | undefined;
}

const NO_ERRORS = { fields: {}, form: undefined } as const;

export const formErrors = <F extends string>(
  error: Error | null,
  fields: readonly F[],
): FormErrors<F> => {
  if (error === null) {
    return NO_ERRORS;
  }

  if (!(error instanceof ApiError)) {
    return { fields: {}, form: "Could not reach the server. Check your connection and try again." };
  }

  if (error.problem === null) {
    return { fields: {}, form: "Something went wrong on our side. Try again in a minute." };
  }

  const byName = new Map<string, F>(fields.map((name) => [name, name]));
  const found: Partial<Record<F, string>> = {};
  const unplaced: string[] = [];

  for (const issue of error.problem.errors ?? []) {
    const field = byName.get(issue.field);

    if (field === undefined) {
      unplaced.push(`${issue.field}: ${issue.message}`);
    } else {
      found[field] ??= issue.message;
    }
  }

  if (unplaced.length > 0) {
    return { fields: found, form: unplaced.join(". ") };
  }

  const placed = Object.keys(found).length > 0;

  return { fields: found, form: placed ? undefined : error.message };
};
