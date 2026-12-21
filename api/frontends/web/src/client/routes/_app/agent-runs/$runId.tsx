import * as stylex from "@stylexjs/stylex";
import { useSuspenseQuery } from "@tanstack/react-query";
import { createFileRoute, Link, notFound } from "@tanstack/react-router";
import { type RefObject, useActionState, useEffect, useRef } from "react";

import { STATUS_LABELS } from "../../../agent-runs.ts";
import { type AgentRunDetail, ApiError, call } from "../../../api/client.ts";
import { formErrors } from "../../../api/problem.ts";
import { agentRunQuery, isFinished, isMoving, queryKeys } from "../../../queries.ts";
import { useRunEvents } from "../../../run-events.ts";
import { color, font, radius, space } from "../../../styles/tokens.stylex.ts";
import { asError, formText } from "../../../ui/forms.ts";
import { layout } from "../../../ui/layout.ts";
import { Alert, Button, Card, Muted, Page, Subtitle, Title } from "../../../ui/primitives.tsx";

const styles = stylex.create({
  output: { overflowWrap: "anywhere", whiteSpace: "pre-wrap" },
  code: { fontFamily: font.mono, overflowWrap: "anywhere" },
  approval: {
    borderColor: color.line,
    borderRadius: radius.control,
    borderStyle: "solid",
    borderWidth: "1px",
    padding: space.s4,
  },
  risk: {
    borderRadius: radius.pill,
    fontSize: font.size12,
    fontWeight: 600,
    justifySelf: "start",
    paddingBlock: space.s1,
    paddingInline: space.s3,
  },
  high: { backgroundColor: color.bad, color: color.onAccent },
  low: { backgroundColor: color.accentSoft, color: color.accentInk },
});

type Approval = AgentRunDetail["approvals"][number];

const riskLabel = (risk: Approval["risk"]): string =>
  `${risk.stakes === "high" ? "High stakes" : "Low stakes"}, ${risk.reversible ? "can be undone" : "cannot be undone"}`;

const numberFormat = new Intl.NumberFormat();

const useStore = () => {
  const { queryClient, me } = Route.useRouteContext();

  return async (run: AgentRunDetail) => {
    queryClient.setQueryData(queryKeys.agentRun(me.tenant_id, run.id), run);
    await queryClient.invalidateQueries({ queryKey: queryKeys.agentRuns(me.tenant_id) });
  };
};

const Approvals = ({ run }: { readonly run: AgentRunDetail }) => {
  const { api } = Route.useRouteContext();
  const store = useStore();
  const pending = run.approvals.filter((approval) => approval.status === "pending");

  const [error, decide, deciding] = useActionState(
    async (_previous: Error | null, data: FormData): Promise<Error | null> => {
      try {
        await store(
          await call(
            api.POST("/api/v1/agent-runs/{id}/approvals", {
              params: { path: { id: run.id } },
              body: {
                approval_id: formText(data, "approval_id"),
                approved: formText(data, "decision") === "approve",
              },
            }),
          ),
        );

        return null;
      } catch (caught) {
        return asError(caught);
      }
    },
    null,
  );

  if (pending.length === 0) {
    return null;
  }

  return (
    <Card>
      <Subtitle>Waiting for your approval</Subtitle>
      {pending.map((approval) => (
        <form
          key={approval.id}
          action={decide}
          aria-label={approval.title}
          {...stylex.props(layout.stack, styles.approval)}
        >
          <input type="hidden" name="approval_id" value={approval.id} />
          <strong>{approval.title}</strong>
          <span
            {...stylex.props(
              styles.risk,
              approval.risk.stakes === "high" ? styles.high : styles.low,
            )}
          >
            {riskLabel(approval.risk)}
          </span>
          <p>{approval.summary}</p>
          <Muted>The agent calls {approval.tool} with</Muted>
          <code {...stylex.props(styles.code)}>{JSON.stringify(approval.arguments)}</code>
          <div {...stylex.props(layout.row)}>
            <Button type="submit" name="decision" value="approve" disabled={deciding}>
              Approve
            </Button>
            <Button type="submit" name="decision" value="deny" variant="danger" disabled={deciding}>
              Deny
            </Button>
          </div>
        </form>
      ))}
      {error === null ? null : <Alert>{formErrors(error, []).form}</Alert>}
    </Card>
  );
};

// Esc stops the run on screen, the way it stops an agent in a terminal. Typing
// fields keep Esc for themselves.
const useEscapeSubmits = (form: RefObject<HTMLFormElement | null>, active: boolean) => {
  useEffect(() => {
    if (!active) {
      return undefined;
    }

    const onKey = (event: KeyboardEvent) => {
      const target = event.target;

      const typing =
        target instanceof HTMLInputElement ||
        target instanceof HTMLTextAreaElement ||
        target instanceof HTMLSelectElement;

      if (event.key === "Escape" && !event.defaultPrevented && !typing) {
        form.current?.requestSubmit();
      }
    };

    document.addEventListener("keydown", onKey);

    return () => {
      document.removeEventListener("keydown", onKey);
    };
  }, [form, active]);
};

const CancelRun = ({ run }: { readonly run: AgentRunDetail }) => {
  const { api } = Route.useRouteContext();
  const store = useStore();
  const form = useRef<HTMLFormElement>(null);

  const [error, cancel, pending] = useActionState(async (): Promise<Error | null> => {
    try {
      await store(
        await call(
          api.POST("/api/v1/agent-runs/{id}/cancel", { params: { path: { id: run.id } } }),
        ),
      );

      return null;
    } catch (caught) {
      return asError(caught);
    }
  }, null);

  useEscapeSubmits(form, !isFinished(run) && !pending);

  if (isFinished(run)) {
    return null;
  }

  return (
    <form ref={form} action={cancel} {...stylex.props(layout.stack)}>
      <div {...stylex.props(layout.row)}>
        <Button type="submit" variant="quiet" disabled={pending} aria-keyshortcuts="Escape">
          {pending ? "Stopping..." : "Stop run"}
        </Button>
        <Muted>or press Esc</Muted>
      </div>
      {error === null ? null : <Alert>{formErrors(error, []).form}</Alert>}
    </form>
  );
};

const Steps = ({ run }: { readonly run: AgentRunDetail }) => (
  <Card>
    <Subtitle>Steps</Subtitle>
    <ol {...stylex.props(layout.list)}>
      {run.steps.map((step) => (
        <li key={`${String(step.seq)}-${step.call_id ?? step.kind}`}>
          {step.kind === "tool_call" ? `${step.tool ?? ""}: ${step.status ?? ""}` : step.kind}
        </li>
      ))}
    </ol>
    <Muted>
      {run.turns} turns, {numberFormat.format(run.usage.input_tokens)} input tokens (
      {numberFormat.format(run.usage.cache_read_tokens)} cached),{" "}
      {numberFormat.format(run.usage.output_tokens)} output tokens
    </Muted>
  </Card>
);

const RunPage = () => {
  const { api, me, queryClient } = Route.useRouteContext();
  const { runId } = Route.useParams();
  const live = useRunEvents({ queryClient, tenantId: me.tenant_id, runId });
  const { data: run } = useSuspenseQuery(agentRunQuery(api, me.tenant_id, runId, live));

  return (
    <Page>
      <Link to="/agent-runs" {...stylex.props(layout.link)}>
        All runs
      </Link>
      <div {...stylex.props(layout.stack)}>
        <Title>{STATUS_LABELS[run.status]}</Title>
        <Muted>
          {isMoving(run) ? "The agent is working. This page updates by itself." : run.input}
        </Muted>
      </div>
      <Approvals run={run} />
      {run.output === "" ? null : (
        <Card>
          <Subtitle>Answer</Subtitle>
          <p {...stylex.props(styles.output)}>{run.output}</p>
        </Card>
      )}
      {run.error === "" ? null : <Alert>{run.error}</Alert>}
      <Steps run={run} />
      <CancelRun run={run} />
    </Page>
  );
};

const RunNotFound = () => (
  <Page>
    <Title>Run not found</Title>
    <Muted>It belongs to another workspace, or it does not exist.</Muted>
    <Link to="/agent-runs" {...stylex.props(layout.link)}>
      All runs
    </Link>
  </Page>
);

export const Route = createFileRoute("/_app/agent-runs/$runId")({
  loader: async ({ context, params }) => {
    try {
      await context.queryClient.query(
        agentRunQuery(context.api, context.me.tenant_id, params.runId),
      );
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        throw notFound();
      }

      throw error;
    }
  },
  component: RunPage,
  notFoundComponent: RunNotFound,
});
