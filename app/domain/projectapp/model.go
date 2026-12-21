package projectapp

import (
	"encoding/json/v2"
	"errors"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/sdk/order"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/name"
	"github.com/serhii12/keelson/foundation/web"
)

// MaxDescription is the longest description in characters. api/openapi.json must match it.
const MaxDescription = 2000

// Project is the wire type. It lists fields one by one, so a new business
// field never reaches clients by accident.
type Project struct {
	ID          string `json:"id"`
	OwnerID     string `json:"owner_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Version     int    `json:"version" doc:"Send it as version to update_project."`
}

// Encode implements web.Encoder.
func (p Project) Encode() ([]byte, string, error) {
	data, err := json.Marshal(p)
	return data, web.JSONContentType, err
}

func toAppProject(p projectbus.Project) Project {
	return Project{
		ID:          p.ID.String(),
		OwnerID:     p.OwnerID.String(),
		Name:        p.Name.String(),
		Description: p.Description,
		CreatedAt:   p.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:   p.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Version:     p.Version,
	}
}

// ProjectItem is a list entry. A summary has id, name and version; full
// adds the fields no next call needs.
type ProjectItem struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Version     int     `json:"version" doc:"Send it as version to update_project."`
	OwnerID     *string `json:"owner_id,omitzero"`
	Description *string `json:"description,omitzero"`
	CreatedAt   *string `json:"created_at,omitzero"`
	UpdatedAt   *string `json:"updated_at,omitzero"`
}

func toProjectItem(p projectbus.Project, full bool) ProjectItem {
	it := ProjectItem{ID: p.ID.String(), Name: p.Name.String(), Version: p.Version}
	if full {
		a := toAppProject(p)
		it.OwnerID, it.Description, it.CreatedAt, it.UpdatedAt = &a.OwnerID, &a.Description, &a.CreatedAt, &a.UpdatedAt
	}
	return it
}

// Detail levels of a list.
const (
	DetailSummary = "summary"
	DetailFull    = "full"
)

// ProjectPage is one page of projects.
type ProjectPage struct {
	Items      []ProjectItem `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty" doc:"Send it as cursor to read the next page."`
	HasMore    bool          `json:"has_more"`
}

// Encode implements web.Encoder.
func (p ProjectPage) Encode() ([]byte, string, error) {
	data, err := json.Marshal(p)
	return data, web.JSONContentType, err
}

// ListProjects is the list input. Zero values take the defaults.
type ListProjects struct {
	Limit  int    `json:"limit,omitzero" schema:"minimum=1,maximum=100,default=20"`
	Cursor string `json:"cursor,omitzero" schema:"maxLength=512" doc:"next_cursor from the previous page."`
	Sort   string `json:"sort,omitzero" schema:"enum=created_at|-created_at|name|-name,default=-created_at"`
	Q      string `json:"q,omitzero" schema:"maxLength=120" doc:"Text the name contains, case-insensitive."`
	Detail string `json:"detail,omitzero" schema:"enum=summary|full,default=summary" doc:"full adds description, owner and timestamps."`
}

var orderByFields = map[string]string{
	"created_at": projectbus.OrderByCreated,
	"name":       projectbus.OrderByName,
}

// Validate checks every field and reports every problem at once.
func (l ListProjects) Validate() error {
	_, _, _, err := l.parse()
	return err
}

func (l ListProjects) parse() (page.Page, order.By, projectbus.Filter, error) {
	var fe web.FieldErrors
	if l.Limit < 0 || l.Limit > page.MaxLimit {
		fe.Add("limit", "must be a number from 1 to 100")
	}
	pg, err := page.Parse("", l.Cursor)
	if err != nil {
		fe.Add("cursor", err.Error())
	}
	if l.Limit > 0 {
		pg.Limit = l.Limit
	}
	ob, err := order.Parse(orderByFields, l.Sort, projectbus.DefaultOrderBy)
	if err != nil {
		fe.Add("sort", "must be one of created_at, -created_at, name, -name")
	}
	if ob.Field == projectbus.OrderByCreated {
		if err := pg.Cursor.CheckTime(); err != nil {
			fe.Add("cursor", err.Error())
		}
	}
	if utf8.RuneCountInString(l.Q) > name.MaxLen {
		fe.Add("q", "must be at most 120 characters")
	}
	if l.Detail != "" && l.Detail != DetailSummary && l.Detail != DetailFull {
		fe.Add("detail", "must be summary or full")
	}
	return pg, ob, projectbus.Filter{NameContains: l.Q}, fe.Err()
}

// ProjectRef names one project.
type ProjectRef struct {
	ID string `json:"id" schema:"format=uuid,maxLength=36" doc:"Project id from list_projects."`
}

func (r ProjectRef) parse() (uuid.UUID, error) { return uuid.Parse(r.ID) }

// OverviewRequest takes no arguments.
type OverviewRequest struct{}

// ProjectOverview is the tenant's projects in one call.
type ProjectOverview struct {
	Total           int           `json:"total"`
	Mine            int           `json:"mine" doc:"Projects the caller owns."`
	ChangedThisWeek int           `json:"changed_this_week" doc:"Projects changed in the last 7 days."`
	Newest          []ProjectItem `json:"newest" doc:"Up to 5 newest projects."`
}

// Deleted is the result of a delete.
type Deleted struct {
	ID string `json:"id"`
}

// NewProject is the create request.
type NewProject struct {
	Name        string `json:"name" schema:"minLength=1,maxLength=120"`
	Description string `json:"description,omitzero" schema:"maxLength=2000"`
}

// Validate checks every field and reports every problem at once.
func (np NewProject) Validate() error {
	var fe web.FieldErrors
	if _, err := name.Parse(np.Name); err != nil {
		fe.Add("name", err.Error())
	}
	if utf8.RuneCountInString(np.Description) > MaxDescription {
		fe.Add("description", "must be at most 2000 characters")
	}
	return fe.Err()
}

// toBusNewProject parses again because a name.Name can only come from Parse.
func toBusNewProject(np NewProject) (projectbus.NewProject, error) {
	n, err := name.Parse(np.Name)
	if err != nil {
		return projectbus.NewProject{}, web.FieldErrors{{Field: "name", Message: err.Error()}}
	}
	return projectbus.NewProject{Name: n, Description: np.Description}, nil
}

// UpdateProject is the PATCH request. Absent fields stay unchanged.
type UpdateProject struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

// Validate checks every present field.
func (up UpdateProject) Validate() error {
	var fe web.FieldErrors
	if up.Name != nil {
		if _, err := name.Parse(*up.Name); err != nil {
			fe.Add("name", err.Error())
		}
	}
	if up.Description != nil && utf8.RuneCountInString(*up.Description) > MaxDescription {
		fe.Add("description", "must be at most 2000 characters")
	}
	return fe.Err()
}

// ProjectChange is the update input: the project, the version the caller
// read, and the fields to change.
type ProjectChange struct {
	ID          string  `json:"id" schema:"format=uuid,maxLength=36" doc:"Project id from list_projects."`
	Version     int     `json:"version" schema:"minimum=1" doc:"Current version from get_project."`
	Name        *string `json:"name" schema:"minLength=1,maxLength=120"`
	Description *string `json:"description" schema:"maxLength=2000"`
}

// Validate checks every present field.
func (pc ProjectChange) Validate() error {
	var fe web.FieldErrors
	if pc.Version < 1 {
		fe.Add("version", "is required; get the project for its current version")
	}
	if err := (UpdateProject{Name: pc.Name, Description: pc.Description}).Validate(); err != nil {
		if more, ok := errors.AsType[web.FieldErrors](err); ok {
			fe = append(fe, more...)
		}
	}
	return fe.Err()
}

func toBusUpdateProject(pc ProjectChange) (projectbus.UpdateProject, error) {
	out := projectbus.UpdateProject{Description: pc.Description}
	if pc.Name != nil {
		n, err := name.Parse(*pc.Name)
		if err != nil {
			return projectbus.UpdateProject{}, web.FieldErrors{{Field: "name", Message: err.Error()}}
		}
		out.Name = &n
	}
	return out, nil
}
