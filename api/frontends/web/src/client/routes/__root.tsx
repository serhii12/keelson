import * as stylex from "@stylexjs/stylex";
import { type QueryClient, useQueryErrorResetBoundary } from "@tanstack/react-query";
import {
  createRootRouteWithContext,
  type ErrorComponentProps,
  Link,
  Outlet,
  useRouter,
} from "@tanstack/react-router";
import { useEffect } from "react";

import { type Api, ApiError } from "../api/client.ts";
import { layout } from "../ui/layout.ts";
import { Alert, Button, Card, Muted, Page, Title } from "../ui/primitives.tsx";

export interface RouterContext {
  readonly queryClient: QueryClient;
  readonly api: Api;
}

const NotFound = () => (
  <Page>
    <Title>Page not found</Title>
    <Link to="/projects" {...stylex.props(layout.link)}>
      Go to your projects
    </Link>
  </Page>
);

// The query error must be reset before router.invalidate() reruns the loaders, or they
// get the cached error back instead of fetching again.
const ErrorScreen = ({ error }: ErrorComponentProps) => {
  const router = useRouter();
  const queryErrorResetBoundary = useQueryErrorResetBoundary();

  useEffect(() => {
    queryErrorResetBoundary.reset();
  }, [queryErrorResetBoundary]);

  const traceId = error instanceof ApiError ? error.problem?.trace_id : undefined;

  return (
    <Page>
      <Card>
        <Title>Something went wrong</Title>
        <Alert>We could not load this page.</Alert>
        <div>
          <Button onClick={() => void router.invalidate()}>Try again</Button>
        </div>
        {traceId === undefined ? null : <Muted>Reference: {traceId}</Muted>}
      </Card>
    </Page>
  );
};

export const Route = createRootRouteWithContext<RouterContext>()({
  component: Outlet,
  notFoundComponent: NotFound,
  errorComponent: ErrorScreen,
});
