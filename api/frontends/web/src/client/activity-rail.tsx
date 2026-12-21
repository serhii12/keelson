import * as stylex from "@stylexjs/stylex";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import type { Activity, Api } from "./api/client.ts";
import { activityQuery } from "./queries.ts";
import { color, font, radius, space } from "./styles/tokens.stylex.ts";
import { layout } from "./ui/layout.ts";
import { Muted } from "./ui/primitives.tsx";

const styles = stylex.create({
  rail: { display: "grid", gap: space.s3 },
  heading: { fontSize: font.size16, fontWeight: 700 },
  item: { display: "grid", gap: space.s1, fontSize: font.size14 },
  badge: {
    borderRadius: radius.pill,
    fontSize: font.size12,
    fontWeight: 600,
    justifySelf: "start",
    paddingBlock: "2px",
    paddingInline: space.s2,
  },
  agent: { backgroundColor: color.accentSoft, color: color.accentInk },
  other: { backgroundColor: color.sunken, color: color.ink2 },
  time: { color: color.ink3, fontSize: font.size12 },
});

const ACTIONS = new Map<string, string>([
  ["project.create", "Created a project"],
  ["project.update", "Changed a project"],
  ["project.delete", "Deleted a project"],
  ["agent.cancel", "Stopped an agent run"],
  ["agent.approval", "Decided an agent's call"],
  ["agent.feedback", "Rated an agent run"],
  ["agent_memory.set", "Saved an agent note"],
  ["agent_memory.delete", "Deleted an agent note"],
  ["webhook.create", "Added a webhook"],
  ["webhook.delete", "Removed a webhook"],
]);

const ACTORS: Readonly<Record<Activity["actor_kind"], string>> = {
  agent: "Agent",
  human: "Person",
  service: "Service",
};

const timeFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "short", timeStyle: "short" });

const Target = ({ activity }: { readonly activity: Activity }) => {
  const runId =
    activity.agent_run_id ?? (activity.action.startsWith("agent.") ? activity.target : undefined);

  if (
    activity.target !== undefined &&
    activity.action.startsWith("project.") &&
    activity.action !== "project.delete"
  ) {
    return (
      <Link
        to="/projects/$projectId"
        params={{ projectId: activity.target }}
        {...stylex.props(layout.link)}
      >
        Open the project
      </Link>
    );
  }

  if (runId !== undefined) {
    return (
      <Link to="/agent-runs/$runId" params={{ runId }} {...stylex.props(layout.link)}>
        Open the run
      </Link>
    );
  }

  return null;
};

// The rail shows what happened in the workspace, so people can see what agents
// did for them. Deciding stays on the run's approval card.
export const ActivityRail = ({
  api,
  tenantId,
}: {
  readonly api: Api;
  readonly tenantId: string;
}) => {
  const activity = useQuery(activityQuery(api, tenantId));

  return (
    <aside aria-labelledby="activity-heading" {...stylex.props(styles.rail)}>
      <h2 id="activity-heading" {...stylex.props(styles.heading)}>
        Recent activity
      </h2>
      {activity.data === undefined ? (
        <Muted>{activity.isError ? "Activity could not load." : "Loading activity..."}</Muted>
      ) : activity.data.items.length === 0 ? (
        <Muted>Changes by you and by your agents show here.</Muted>
      ) : (
        <ol {...stylex.props(layout.list)}>
          {activity.data.items.map((item) => (
            <li key={item.id} {...stylex.props(styles.item)}>
              <span
                {...stylex.props(
                  styles.badge,
                  item.actor_kind === "agent" ? styles.agent : styles.other,
                )}
              >
                {ACTORS[item.actor_kind]}
              </span>
              <span>{ACTIONS.get(item.action) ?? item.action}</span>
              <time dateTime={item.at} {...stylex.props(styles.time)}>
                {timeFormat.format(new Date(item.at))}
              </time>
              <Target activity={item} />
            </li>
          ))}
        </ol>
      )}
    </aside>
  );
};
