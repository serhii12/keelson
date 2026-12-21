package projectapp

import (
	"context"
	"errors"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/domain/projectbus/extensions/projectaudit"
	"github.com/serhii12/keelson/business/domain/projectbus/extensions/projectotel"
	"github.com/serhii12/keelson/business/domain/projectbus/stores/projectdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/foundation/otel"
)

// CreatedJob is the job kind enqueued with every new project.
const CreatedJob = "project.created"

// CreatedPayload is the payload of a CreatedJob.
type CreatedPayload struct {
	ProjectID uuid.UUID `json:"project_id"`
}

type actions struct {
	list     *action.Action[ListProjects, ProjectPage]
	overview *action.Action[OverviewRequest, ProjectOverview]
	get      *action.Action[ProjectRef, Project]
	create   *action.Action[NewProject, Project]
	update   *action.Action[ProjectChange, Project]
	delete   *action.Action[ProjectRef, Deleted]
}

// Actions returns the project actions for the registry.
func Actions() []action.Def {
	a := newActions()
	return []action.Def{a.list, a.overview, a.get, a.create, a.update, a.delete}
}

var (
	errNotFound = action.Fail(action.NotFound, "Project not found.", "Use list_projects to find a valid id.")
	errStale    = action.Fail(action.PreconditionFailed, "The project changed since you read it.",
		"Use get_project for the current version, then retry with it.")
)

func newActions() actions {
	read := action.Risk{Stakes: action.Low, Reversible: true}
	return actions{
		list: &action.Action[ListProjects, ProjectPage]{
			Name: "list_projects", Title: "List projects", Class: action.Read, Risk: read, Scope: auth.ScopeProjectsRead,
			Description: "List projects in the tenant, newest first, with an optional name filter. Use get_project when you have the id. " +
				"Returns 20 per page with id, name and version; detail full adds the rest.",
			Next:    []string{"get_project"},
			Pattern: `Find a project by name: list_projects {"q":"Apollo","limit":5}`,
			Run:     listProjects,
		},
		overview: &action.Action[OverviewRequest, ProjectOverview]{
			Name: "get_project_overview", Title: "Get the project overview", Class: action.Read, Risk: read, Scope: auth.ScopeProjectsRead,
			Doors:    []action.Door{action.Agent, action.MCP},
			DoorsWhy: "an agent's first look at the tenant in one call; the screens page through the list route",
			Description: "Get the tenant's project counts and its 5 newest projects in one call. " +
				"Call it first to see what exists; use list_projects to search or page.",
			Next:    []string{"get_project", "list_projects"},
			Pattern: `See what the workspace holds: get_project_overview {}`,
			Run:     projectOverview,
		},
		get: &action.Action[ProjectRef, Project]{
			Name: "get_project", Title: "Get a project", Class: action.Read, Risk: read, Scope: auth.ScopeProjectsRead,
			Description: "Get one project by id, with its current version. Use list_projects to find an id by name. " +
				"Call it before update_project, which needs the version.",
			Next:    []string{"update_project"},
			Pattern: `Read a project before changing it: get_project {"id":"<id from list_projects>"}`,
			Run:     getProject,
		},
		create: &action.Action[NewProject, Project]{
			Name: "create_project", Title: "Create a project", Class: action.Create, Risk: read, Scope: auth.ScopeProjectsWrite,
			Description: "Create a project with a name and an optional description. " +
				"Use update_project to change a project that exists.",
			Next:    []string{"get_project"},
			Pattern: `Start a project: create_project {"name":"Apollo"}`,
			Run:     createProject,
		},
		update: &action.Action[ProjectChange, Project]{
			Name: "update_project", Title: "Update a project", Class: action.Update, Risk: read, Scope: auth.ScopeProjectsWrite,
			Description: "Change the name or description of a project. Send the version from get_project; " +
				"a stale version fails. Omitted fields stay unchanged.",
			Next:    []string{"get_project"},
			Pattern: `Rename a project: update_project {"id":"<id>","version":3,"name":"Apollo 2"}`,
			Owner: func(ctx context.Context, c action.Caller, in ProjectChange) (uuid.UUID, error) {
				return projectOwner(ctx, c, in.ID)
			},
			Run: updateProject,
		},
		delete: &action.Action[ProjectRef, Deleted]{
			Name: "delete_project", Title: "Delete a project", Class: action.Delete,
			Risk: action.Risk{Stakes: action.High, Reversible: false}, Scope: auth.ScopeProjectsWrite,
			Description: "Delete a project for good. Only its owner or a tenant admin can delete it. " +
				"Use update_project to rename instead. An agent call waits for a person to approve.",
			Summary: "Deletes the project for good. It cannot be restored.",
			Next:    []string{"list_projects"},
			Run:     deleteProject,
		},
	}
}

func bus(c action.Caller) projectbus.ExtBusiness {
	return projectbus.New(projectdb.New(c.Q),
		projectotel.NewExtension(),
		projectaudit.NewExtension(auditbus.New(auditdb.New(c.Q)), c.UserID, c.Actor, c.IP),
	)
}

func listProjects(ctx context.Context, c action.Caller, in ListProjects) (ProjectPage, error) {
	pg, ob, filter, err := in.parse()
	if err != nil {
		return ProjectPage{}, err
	}
	ps, next, err := bus(c).Query(ctx, c.TenantID, filter, ob, pg)
	if err != nil {
		return ProjectPage{}, err
	}
	out := ProjectPage{Items: make([]ProjectItem, 0, len(ps)), HasMore: next != nil}
	for _, p := range ps {
		out.Items = append(out.Items, toProjectItem(p, in.Detail == DetailFull))
	}
	if next != nil {
		out.NextCursor = next.Encode()
	}
	return out, nil
}

// overviewNewest is small, so the overview stays a fraction of a default list page.
const overviewNewest = 5

func projectOverview(ctx context.Context, c action.Caller, _ OverviewRequest) (ProjectOverview, error) {
	b := bus(c)
	o, err := b.Overview(ctx, c.TenantID, c.UserID, time.Now().Add(-7*24*time.Hour))
	if err != nil {
		return ProjectOverview{}, err
	}
	ps, _, err := b.Query(ctx, c.TenantID, projectbus.Filter{}, projectbus.DefaultOrderBy, page.Page{Limit: overviewNewest})
	if err != nil {
		return ProjectOverview{}, err
	}
	out := ProjectOverview{Total: o.Total, Mine: o.Mine, ChangedThisWeek: o.ChangedSince, Newest: make([]ProjectItem, 0, len(ps))}
	for _, p := range ps {
		out.Newest = append(out.Newest, toProjectItem(p, false))
	}
	return out, nil
}

func getProject(ctx context.Context, c action.Caller, in ProjectRef) (Project, error) {
	p, err := load(ctx, c, in.ID)
	if err != nil {
		return Project{}, err
	}
	return toAppProject(p), nil
}

func createProject(ctx context.Context, c action.Caller, in NewProject) (Project, error) {
	np, err := toBusNewProject(in)
	if err != nil {
		return Project{}, err
	}
	np.OwnerID = c.UserID
	p, err := bus(c).Create(ctx, c.TenantID, np)
	if err != nil {
		return Project{}, err
	}

	// The job commits or rolls back with the project, so no job is lost or orphaned.
	if err := jobs.Enqueue(ctx, c.Q, c.TenantID, CreatedJob, CreatedPayload{ProjectID: p.ID}, time.Now()); err != nil {
		return Project{}, err
	}
	otel.AddEvent(ctx, attribute.String("app.event", CreatedJob))
	return toAppProject(p), nil
}

func updateProject(ctx context.Context, c action.Caller, in ProjectChange) (Project, error) {
	up, err := toBusUpdateProject(in)
	if err != nil {
		return Project{}, err
	}
	p, err := load(ctx, c, in.ID)
	if err != nil {
		return Project{}, err
	}
	p, err = bus(c).Update(ctx, p, up, in.Version)
	switch {
	case errors.Is(err, projectbus.ErrVersionConflict):
		return Project{}, errStale
	case err != nil:
		return Project{}, err
	}
	otel.AddEvent(ctx, attribute.String("app.event", "project.updated"))
	return toAppProject(p), nil
}

func deleteProject(ctx context.Context, c action.Caller, in ProjectRef) (Deleted, error) {
	p, err := load(ctx, c, in.ID)
	if err != nil {
		return Deleted{}, err
	}
	if p.OwnerID != c.UserID && !c.Admin {
		return Deleted{}, action.Fail(action.PermissionDenied, "Only the project owner or a tenant admin can delete it.",
			"Ask the owner or a tenant admin to delete it.")
	}
	if err := bus(c).Delete(ctx, c.UserID, p); err != nil {
		return Deleted{}, err
	}
	otel.AddEvent(ctx, attribute.String("app.event", "project.deleted"))
	return Deleted{ID: p.ID.String()}, nil
}

// load gives the same error for a malformed id, an id in another tenant and
// a missing id, so a response never reveals which ids exist elsewhere.
// projectOwner returns uuid.Nil() for a project that does not exist, so the
// call runs and fails with not_found.
func projectOwner(ctx context.Context, c action.Caller, id string) (uuid.UUID, error) {
	p, err := load(ctx, c, id)
	if errors.Is(err, errNotFound) {
		return uuid.Nil(), nil
	}
	return p.OwnerID, err
}

func load(ctx context.Context, c action.Caller, id string) (projectbus.Project, error) {
	pid, err := ProjectRef{ID: id}.parse()
	if err != nil {
		return projectbus.Project{}, errNotFound
	}
	p, err := bus(c).QueryByID(ctx, c.TenantID, pid)
	switch {
	case errors.Is(err, projectbus.ErrNotFound):
		return projectbus.Project{}, errNotFound
	case err != nil:
		return projectbus.Project{}, err
	}
	return p, nil
}
