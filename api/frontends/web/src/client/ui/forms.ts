export const formText = (data: FormData, name: string): string => {
  const value = data.get(name);

  return value instanceof File ? "" : (value ?? "");
};

export const asError = (cause: unknown): Error =>
  cause instanceof Error ? cause : new Error("Unexpected failure", { cause });
