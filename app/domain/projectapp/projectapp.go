// Package projectapp is the HTTP door and the action definitions for
// projects. The tenant always comes from the verified principal, never from
// the client.
package projectapp

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/foundation/web"
)

var queryParams = []string{"limit", "cursor", "sort", "q"}

func bindList(r *http.Request) (ListProjects, error) {
	qs, fe, err := web.Query(r, queryParams...)
	if err != nil {
		return ListProjects{}, errs.Errorf(errs.InvalidArgument, "The query string is malformed.")
	}
	// The screens and scripts behind this route read every field, so it always asks for full items.
	in := ListProjects{Cursor: qs.Get("cursor"), Sort: qs.Get("sort"), Q: strings.TrimSpace(qs.Get("q")), Detail: DetailFull}
	if v := qs.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fe.Add("limit", "must be a number from 1 to 100")
		}
		in.Limit = max(n, 0)
	}
	if err := in.Validate(); err != nil {
		if more, ok := errors.AsType[web.FieldErrors](err); ok {
			fe = append(fe, more...)
		}
	}
	return in, fe.Err()
}

func bindRef(r *http.Request) (ProjectRef, error) { return ProjectRef{ID: web.Param(r, "id")}, nil }

func bindCreate(r *http.Request) (NewProject, error) {
	var np NewProject
	err := web.Decode(r, &np)
	return np, err
}

func bindUpdate(r *http.Request) (ProjectChange, error) {
	ifMatch := r.Header.Get("If-Match")
	if ifMatch == "" {
		return ProjectChange{}, errs.Errorf(errs.PreconditionRequired, "Send If-Match with the ETag from your last read.")
	}
	version, err := strconv.Atoi(strings.Trim(ifMatch, `"`))
	if err != nil || version < 1 {
		return ProjectChange{}, errs.Errorf(errs.PreconditionFailed, "If-Match does not match the current version.")
	}
	var up UpdateProject
	if err := web.Decode(r, &up); err != nil {
		return ProjectChange{}, err
	}
	return ProjectChange{ID: web.Param(r, "id"), Version: version, Name: up.Name, Description: up.Description}, nil
}

func respondPage(p ProjectPage) web.Encoder { return p }

func respondProject(p Project) web.Encoder {
	return web.JSON{Value: p, Header: etag(p.Version)}
}

func respondCreated(p Project) web.Encoder {
	h := etag(p.Version)
	h.Set("Location", "/api/v1/projects/"+p.ID)
	return web.JSON{Status: http.StatusCreated, Value: p, Header: h}
}

func respondDeleted(Deleted) web.Encoder { return nil }

func etag(version int) http.Header {
	return http.Header{"Etag": {`"` + strconv.Itoa(version) + `"`}}
}
