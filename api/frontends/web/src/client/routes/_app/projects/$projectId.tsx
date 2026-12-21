import * as stylex from "@stylexjs/stylex";
import { useSuspenseQuery } from "@tanstack/react-query";
import { createFileRoute, Link, notFound, useNavigate } from "@tanstack/react-router";
import { useActionState, useState } from "react";

import { ApiError, call, isApiError, send } from "../../../api/client.ts";
import { formErrors } from "../../../api/problem.ts";
import { etagOf, projectQuery, queryKeys, type VersionedProject } from "../../../queries.ts";
import { asError, formText } from "../../../ui/forms.ts";
import { layout } from "../../../ui/layout.ts";
import {
  Alert,
  Button,
  Card,
  Muted,
  Page,
  Subtitle,
  TextArea,
  TextField,
  Title,
} from "../../../ui/primitives.tsx";

const dateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

interface EditState {
  readonly error: Error | null;
  readonly name: string;
  readonly description: string;
}

const EditProject = ({ current }: { readonly current: VersionedProject }) => {
  const { api, queryClient, me } = Route.useRouteContext();
  const { project, etag } = current;
  const key = queryKeys.project(me.tenant_id, project.id);

  const [state, save, pending] = useActionState(
    async (_previous: EditState, data: FormData): Promise<EditState> => {
      const body = { name: formText(data, "name"), description: formText(data, "description") };

      try {
        const { data: saved, response } = await send(
          api.PATCH("/api/v1/projects/{id}", {
            params: { path: { id: project.id }, header: { "If-Match": etag } },
            body,
          }),
        );

        queryClient.setQueryData(key, { project: saved, etag: etagOf(response) });
        await queryClient.invalidateQueries({ queryKey: queryKeys.projects(me.tenant_id) });

        return { error: null, ...body };
      } catch (caught) {
        return { error: asError(caught), ...body };
      }
    },
    { error: null, name: project.name, description: project.description },
  );

  if (state.error !== null && isApiError(state.error, 412)) {
    return (
      <Card>
        <Alert>Someone else changed this project. Reload to see their version.</Alert>
        <div>
          <Button onClick={() => void queryClient.invalidateQueries({ queryKey: key })}>
            Reload
          </Button>
        </div>
      </Card>
    );
  }

  const errors = formErrors(state.error, ["name", "description"]);

  return (
    <Card>
      <Subtitle>Edit</Subtitle>
      <form action={save} noValidate {...stylex.props(layout.stack)}>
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
          rows={4}
          maxLength={2000}
          defaultValue={state.description}
          error={errors.fields.description}
        />
        {errors.form === undefined ? null : <Alert>{errors.form}</Alert>}
        <div>
          <Button type="submit" disabled={pending}>
            {pending ? "Saving..." : "Save changes"}
          </Button>
        </div>
      </form>
    </Card>
  );
};

const DeleteProject = ({ projectId }: { readonly projectId: string }) => {
  const { api, queryClient, me } = Route.useRouteContext();
  const navigate = useNavigate();
  const [confirming, setConfirming] = useState(false);

  const [error, remove, pending] = useActionState(async (): Promise<Error | null> => {
    try {
      await call(api.DELETE("/api/v1/projects/{id}", { params: { path: { id: projectId } } }));
      queryClient.removeQueries({ queryKey: queryKeys.project(me.tenant_id, projectId) });
      await queryClient.invalidateQueries({ queryKey: queryKeys.projects(me.tenant_id) });
      await navigate({ to: "/projects" });

      return null;
    } catch (caught) {
      return asError(caught);
    }
  }, null);

  if (!confirming) {
    return (
      <div>
        <Button variant="danger" onClick={() => setConfirming(true)}>
          Delete project
        </Button>
      </div>
    );
  }

  return (
    <Card>
      <Alert>Delete this project? This cannot be undone.</Alert>
      <form action={remove} {...stylex.props(layout.row)}>
        <Button type="submit" variant="danger" disabled={pending}>
          {pending ? "Deleting..." : "Yes, delete"}
        </Button>
        <Button variant="quiet" onClick={() => setConfirming(false)}>
          Cancel
        </Button>
      </form>
      {error === null ? null : <Alert>{formErrors(error, []).form}</Alert>}
    </Card>
  );
};

const ProjectPage = () => {
  const { api, me } = Route.useRouteContext();
  const { projectId } = Route.useParams();
  const { data: current } = useSuspenseQuery(projectQuery(api, me.tenant_id, projectId));

  return (
    <Page>
      <Link to="/projects" {...stylex.props(layout.link)}>
        All projects
      </Link>
      <div {...stylex.props(layout.stack)}>
        <Title>{current.project.name}</Title>
        <Muted>Created {dateFormat.format(new Date(current.project.created_at))}</Muted>
        <Link
          to="/agent-runs"
          search={{ view: "project", ids: current.project.id }}
          {...stylex.props(layout.link)}
        >
          Ask an agent about this project
        </Link>
      </div>
      <EditProject key={current.etag} current={current} />
      <DeleteProject projectId={current.project.id} />
    </Page>
  );
};

const ProjectNotFound = () => (
  <Page>
    <Title>Project not found</Title>
    <Muted>It was deleted, or it belongs to another workspace.</Muted>
    <Link to="/projects" {...stylex.props(layout.link)}>
      All projects
    </Link>
  </Page>
);

export const Route = createFileRoute("/_app/projects/$projectId")({
  loader: async ({ context, params }) => {
    try {
      await context.queryClient.query(
        projectQuery(context.api, context.me.tenant_id, params.projectId),
      );
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        throw notFound();
      }

      throw error;
    }
  },
  component: ProjectPage,
  notFoundComponent: ProjectNotFound,
});
