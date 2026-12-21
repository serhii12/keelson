import * as stylex from "@stylexjs/stylex";
import { createFileRoute, Link, Outlet, redirect, useRouter } from "@tanstack/react-router";
import { useActionState } from "react";

import { call, isApiError, type Me } from "../api/client.ts";
import { formErrors } from "../api/problem.ts";
import { meQuery, queryKeys } from "../queries.ts";
import { color, font, space } from "../styles/tokens.stylex.ts";
import { asError, formText } from "../ui/forms.ts";
import { layout } from "../ui/layout.ts";
import { Alert, Button, Select } from "../ui/primitives.tsx";

const styles = stylex.create({
  bar: {
    backgroundColor: color.surface,
    boxShadow: `0 1px 0 ${color.line}`,
    fontFamily: font.body,
    paddingBlock: space.s2,
    paddingInline: space.s4,
  },
  brand: { color: color.ink, fontWeight: 700 },
  tenant: { color: color.ink2, fontSize: font.size14, fontWeight: 600 },
  user: { color: color.ink3, fontSize: font.size14 },
});

const TenantSwitcher = ({ me }: { readonly me: Me }) => {
  const { api, queryClient } = Route.useRouteContext();
  const router = useRouter();

  const [error, switchTenant, pending] = useActionState(
    async (_previous: Error | null, data: FormData) => {
      try {
        const next = await call(
          api.PUT("/api/v1/me/tenant", { body: { tenant_id: formText(data, "tenant_id") } }),
        );

        queryClient.setQueryData(queryKeys.me, next);
        await router.navigate({ to: "/projects" });
        await router.invalidate();

        return null;
      } catch (caught) {
        return asError(caught);
      }
    },
    null,
  );

  return (
    <form action={switchTenant} {...stylex.props(layout.row)}>
      <Select label="Workspace" name="tenant_id" defaultValue={me.tenant_id}>
        {me.memberships.map((membership) => (
          <option key={membership.tenant_id} value={membership.tenant_id}>
            {membership.tenant_name}
          </option>
        ))}
      </Select>
      <Button type="submit" variant="secondary" disabled={pending}>
        Switch
      </Button>
      {error === null ? null : <Alert>{formErrors(error, []).form}</Alert>}
    </form>
  );
};

const SignOut = () => {
  const { api, queryClient } = Route.useRouteContext();
  const router = useRouter();

  // An expired session makes logout fail with 401. The user is signed out either way.
  const signOut = async () => {
    await call(api.POST("/auth/logout")).catch(() => undefined);
    queryClient.clear();
    await router.navigate({ to: "/signin" });
  };

  return (
    <form action={signOut}>
      <Button type="submit" variant="quiet">
        Sign out
      </Button>
    </form>
  );
};

const AppLayout = () => {
  const { me } = Route.useRouteContext();
  const tenant = me.memberships.find((membership) => membership.tenant_id === me.tenant_id);

  return (
    <>
      <header {...stylex.props(styles.bar)}>
        <div {...stylex.props(layout.row, layout.between)}>
          <div {...stylex.props(layout.row)}>
            <span {...stylex.props(styles.brand)}>Keelson</span>
            <span {...stylex.props(styles.tenant)}>{tenant?.tenant_name}</span>
            <nav {...stylex.props(layout.row)}>
              <Link to="/projects" {...stylex.props(layout.link)}>
                Projects
              </Link>
              <Link to="/agent-runs" {...stylex.props(layout.link)}>
                Agent runs
              </Link>
            </nav>
          </div>
          <div {...stylex.props(layout.row)}>
            {me.memberships.length > 1 ? <TenantSwitcher me={me} /> : null}
            <span {...stylex.props(styles.user)}>{me.email}</span>
            <SignOut />
          </div>
        </div>
      </header>
      <Outlet />
    </>
  );
};

export const Route = createFileRoute("/_app")({
  beforeLoad: async ({ context, location }) => {
    try {
      return { me: await context.queryClient.query(meQuery(context.api)) };
    } catch (error) {
      if (error instanceof Error && isApiError(error, 401)) {
        throw redirect({ to: "/signin", search: { return_to: location.href } });
      }

      throw error;
    }
  },
  component: AppLayout,
});
