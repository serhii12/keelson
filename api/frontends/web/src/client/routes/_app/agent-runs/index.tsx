import * as stylex from "@stylexjs/stylex";
import { useSuspenseInfiniteQuery } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useActionState } from "react";

import { STATUS_LABELS } from "../../../agent-runs.ts";
import { type AgentName, call } from "../../../api/client.ts";
import { formErrors } from "../../../api/problem.ts";
import { type Attempt, nextAttempt } from "../../../idempotency.ts";
import { agentRunsQuery, queryKeys } from "../../../queries.ts";
import { describeContext, parseRunSearch, toRunContext } from "../../../run-context.ts";
import { asError, formText } from "../../../ui/forms.ts";
import { layout } from "../../../ui/layout.ts";
import {
  Alert,
  Button,
  Card,
  Muted,
  Page,
  Select,
  Subtitle,
  TextArea,
  Title,
} from "../../../ui/primitives.tsx";

const AGENTS: Readonly<Record<AgentName, string>> = {
  "project-summarizer": "Project summarizer",
};

const isAgentName = (value: string): value is AgentName => Object.hasOwn(AGENTS, value);

interface StartState {
  readonly attempt: Attempt | null;
  readonly error: Error | null;
  readonly input: string;
}

const EMPTY: StartState = { attempt: null, error: null, input: "" };

const StartRun = () => {
  const { api, queryClient, me } = Route.useRouteContext();
  const navigate = useNavigate();
  const context = toRunContext(Route.useSearch());

  const [state, start, pending] = useActionState(
    async (previous: StartState, data: FormData): Promise<StartState> => {
      const agent = formText(data, "agent");
      const input = formText(data, "input");

      if (!isAgentName(agent)) {
        return { attempt: previous.attempt, error: new Error("Pick an agent."), input };
      }

      const body = context === undefined ? { agent, input } : { agent, input, context };
      const attempt = nextAttempt(previous.attempt, JSON.stringify(body));

      try {
        const run = await call(
          api.POST("/api/v1/agent-runs", {
            params: { header: { "Idempotency-Key": attempt.key } },
            body,
          }),
        );

        await queryClient.invalidateQueries({ queryKey: queryKeys.agentRuns(me.tenant_id) });
        await navigate({ to: "/agent-runs/$runId", params: { runId: run.id } });

        return EMPTY;
      } catch (caught) {
        return { attempt, error: asError(caught), input };
      }
    },
    EMPTY,
  );

  const errors = formErrors(state.error, ["agent", "input"]);

  return (
    <Card>
      <Subtitle>New run</Subtitle>
      <form action={start} noValidate {...stylex.props(layout.stack)}>
        <Select label="Agent" name="agent" defaultValue="project-summarizer">
          {Object.entries(AGENTS).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        {context === undefined ? null : (
          <div {...stylex.props(layout.row)}>
            <Muted>The agent sees {describeContext(context)}.</Muted>
            <Link to="/agent-runs" search={{}} {...stylex.props(layout.link)}>
              Leave it out
            </Link>
          </div>
        )}
        <TextArea
          label="Task"
          name="input"
          rows={3}
          required
          maxLength={4000}
          defaultValue={state.input}
          error={errors.fields.input}
        />
        {errors.form === undefined ? null : <Alert>{errors.form}</Alert>}
        <div>
          <Button type="submit" disabled={pending}>
            {pending ? "Starting..." : "Start run"}
          </Button>
        </div>
      </form>
    </Card>
  );
};

const RunList = () => {
  const { api, me } = Route.useRouteContext();
  const runs = useSuspenseInfiniteQuery(agentRunsQuery(api, me.tenant_id));
  const items = runs.data.pages.flatMap((page) => page.items);

  if (items.length === 0) {
    return <Muted>No runs yet.</Muted>;
  }

  return (
    <Card>
      <ul {...stylex.props(layout.list)}>
        {items.map((run) => (
          <li key={run.id} {...stylex.props(layout.row, layout.between)}>
            <Link to="/agent-runs/$runId" params={{ runId: run.id }} {...stylex.props(layout.link)}>
              {run.input}
            </Link>
            <Muted>{STATUS_LABELS[run.status]}</Muted>
          </li>
        ))}
      </ul>
      {runs.hasNextPage ? (
        <div>
          <Button
            variant="secondary"
            disabled={runs.isFetchingNextPage}
            onClick={() => void runs.fetchNextPage()}
          >
            {runs.isFetchingNextPage ? "Loading..." : "Show more"}
          </Button>
        </div>
      ) : null}
    </Card>
  );
};

const AgentRunsPage = () => (
  <Page>
    <Title>Agent runs</Title>
    <StartRun />
    <RunList />
  </Page>
);

export const Route = createFileRoute("/_app/agent-runs/")({
  validateSearch: parseRunSearch,
  loader: ({ context }) =>
    context.queryClient.infiniteQuery(agentRunsQuery(context.api, context.me.tenant_id)),
  component: AgentRunsPage,
});
