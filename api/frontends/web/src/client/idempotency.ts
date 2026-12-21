export interface Attempt {
  readonly key: string;
  readonly body: string;
}

// A retry of the same input must reuse the key, or a lost response creates a second project.
// Changed input needs a new key, or the server answers 422 for a key reused with another body.
export const nextAttempt = (previous: Attempt | null, body: string): Attempt =>
  previous?.body === body ? previous : { key: crypto.randomUUID(), body };
