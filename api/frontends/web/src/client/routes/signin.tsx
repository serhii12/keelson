import * as stylex from "@stylexjs/stylex";
import { createFileRoute } from "@tanstack/react-router";

import { layout } from "../ui/layout.ts";
import { Alert, Card, Muted, Page, Title } from "../ui/primitives.tsx";

interface SignInSearch {
  error?: true;
  return_to?: string;
}

type SearchValue = string | number | boolean | null | undefined;

const parseSearch = (search: Readonly<Record<string, SearchValue>>): SignInSearch => {
  const parsed: SignInSearch = {};
  const returnTo = search["return_to"];

  if (search["error"] !== undefined) {
    parsed.error = true;
  }

  if (returnTo !== undefined && returnTo !== null) {
    parsed.return_to = String(returnTo);
  }

  return parsed;
};

const SignIn = () => {
  const { error, return_to: returnTo = "/projects" } = Route.useSearch();

  return (
    <Page>
      <Card>
        <Title>Sign in</Title>
        <Muted>Use your company account to continue.</Muted>
        {error === undefined ? null : <Alert>We could not sign you in. Please try again.</Alert>}
        <a
          href={`/auth/login?return_to=${encodeURIComponent(returnTo)}`}
          {...stylex.props(layout.link)}
        >
          Continue to sign in
        </a>
      </Card>
    </Page>
  );
};

export const Route = createFileRoute("/signin")({
  validateSearch: parseSearch,
  component: SignIn,
});
