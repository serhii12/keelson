import * as stylex from "@stylexjs/stylex";
import { useSuspenseInfiniteQuery } from "@tanstack/react-query";
import { createFileRoute, Link, useNavigate } from "@tanstack/react-router";
import { useActionState } from "react";

import { ActivityRail } from "../../../activity-rail.tsx";
import { call, type ProjectSort } from "../../../api/client.ts";
import { formErrors } from "../../../api/problem.ts";
import { type Attempt, nextAttempt } from "../../../idempotency.ts";
import { DEFAULT_SORT, parseProjectsSearch } from "../../../projects-search.ts";
import { projectsQuery, queryKeys } from "../../../queries.ts";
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
  TextField,
  Title,
} from "../../../ui/primitives.tsx";

const SORT_LABELS: Readonly<Record<ProjectSort, string>> = {
  "-created_at": "Newest first",
  created_at: "Oldest first",
  name: "Name A to Z",
  "-name": "Name Z to A",
};

interface CreateState {
  readonly attempt: Attempt | null;
  readonly error: Error | null;
  readonly name: string;
  readonly description: string;
}

const EMPTY: CreateState = { attempt: null, error: null, name: "", description: "" };

const CreateProject = () => {
  const { api, queryClient, me } = Route.useRouteContext();
  const navigate = useNavigate();

  const [state, create, pending] = useActionState(
    async (previous: CreateState, data: FormData): Promise<CreateState> => {
      const body = { name: formText(data, "name"), description: formText(data, "description") };
      const attempt = nextAttempt(previous.attempt, JSON.stringify(body));

      try {
        const project = await call(
          api.POST("/api/v1/projects", {
            params: { header: { "Idempotency-Key": attempt.key } },
            body,
          }),
        );

        await queryClient.invalidateQueries({ queryKey: queryKeys.projects(me.tenant_id) });
        await navigate({ to: "/projects/$projectId", params: { projectId: project.id } });

        return EMPTY;
      } catch (caught) {
        return { attempt, error: asError(caught), ...body };
      }
    },
    EMPTY,
  );

  const errors = formErrors(state.error, ["name", "description"]);

  return (
    <Card>
      <Subtitle>New project</Subtitle>
      <form action={create} noValidate {...stylex.props(layout.stack)}>
        <TextField
          label="Name"
          name="name"
          autoComplete="off"
          required
          maxLength={120}
          defaultValue={state.name}
          error={errors.fields.name}
        />
        <TextArea
          label="Description"
          name="description"
          rows={3}
          maxLength={2000}
          defaultValue={state.description}
          error={errors.fields.description}
        />
        {errors.form === undefined ? null : <Alert>{errors.form}</Alert>}
        <div>
          <Button type="submit" disabled={pending}>
            {pending ? "Creating..." : "Create project"}
          </Button>
        </div>
      </form>
    </Card>
  );
};

const SearchForm = () => {
  const search = Route.useSearch();
  const navigate = useNavigate();

  const apply = async (data: FormData) => {
    await navigate({
      to: "/projects",
      search: parseProjectsSearch({ q: formText(data, "q"), sort: formText(data, "sort") }),
    });
  };

  return (
    <search>
      <form action={apply} {...stylex.props(layout.row)}>
        <TextField label="Search" name="q" type="search" defaultValue={search.q ?? ""} />
        <Select label="Sort" name="sort" defaultValue={search.sort ?? DEFAULT_SORT}>
          {Object.entries(SORT_LABELS).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </Select>
        <Button type="submit" variant="secondary">
          Apply
        </Button>
      </form>
    </search>
  );
};

const ProjectList = () => {
  const { api, me } = Route.useRouteContext();
  const search = Route.useSearch();
  const projects = useSuspenseInfiniteQuery(projectsQuery(api, me.tenant_id, search));
  const items = projects.data.pages.flatMap((page) => page.items);

  if (items.length === 0) {
    return <Muted>{search.q === undefined ? "No projects yet." : "No projects match."}</Muted>;
  }

  return (
    <Card>
      <ul {...stylex.props(layout.list)}>
        {items.map((project) => (
          <li key={project.id}>
            <Link
              to="/projects/$projectId"
              params={{ projectId: project.id }}
              {...stylex.props(layout.link)}
            >
              {project.name}
            </Link>
          </li>
        ))}
      </ul>
      {projects.hasNextPage ? (
        <div>
          <Button
            variant="secondary"
            disabled={projects.isFetchingNextPage}
            onClick={() => void projects.fetchNextPage()}
          >
            {projects.isFetchingNextPage ? "Loading..." : "Show more"}
          </Button>
        </div>
      ) : null}
    </Card>
  );
};

const AskAgent = () => {
  const search = Route.useSearch();

  return (
    <Link to="/agent-runs" search={{ view: "projects", ...search }} {...stylex.props(layout.link)}>
      Ask an agent about this list
    </Link>
  );
};

const ProjectsPage = () => {
  const { api, me } = Route.useRouteContext();

  return (
    <Page aside={<ActivityRail api={api} tenantId={me.tenant_id} />}>
      <Title>Projects</Title>
      <CreateProject />
      <SearchForm />
      <AskAgent />
      <ProjectList />
    </Page>
  );
};

export const Route = createFileRoute("/_app/projects/")({
  validateSearch: parseProjectsSearch,
  loaderDeps: ({ search }) => search,
  loader: ({ context, deps }) =>
    context.queryClient.infiniteQuery(projectsQuery(context.api, context.me.tenant_id, deps)),
  component: ProjectsPage,
});
