package lxd

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// collections are the paths of the kinds of object info reads.
var collections = map[string]string{
	"project":        "projects",
	"network":        "networks",
	"storage_pool":   "storage-pools",
	"storage_volume": "storage-pools/%s/volumes/custom",
	"profile":        "profiles",
	"instance":       "instances",
}

type infoIn struct {
	Kind string `sidereal:"kind,required,enum=project|network|storage_pool|storage_volume|profile|instance"`
	Name string `sidereal:"name,required"`
	Pool string `sidereal:"pool" doc:"the storage pool, for a storage_volume"`
}

type queryIn struct {
	Path string `sidereal:"path,required" doc:"an API path such as /1.0/resources; read with GET in the endpoint's project"`
}

type objectOut struct {
	Exists bool   `sidereal:"exists"`
	JSON   string `sidereal:"json" doc:"the object as LXD gives it, for json.decode"`
}

func info(ctx sdk.Ctx, s *session, in infoIn) (objectOut, error) {
	path := collections[in.Kind]
	switch {
	case in.Kind == "storage_volume" && in.Pool == "":
		return objectOut{}, sdk.Errorf("invalid_argument", "a storage_volume needs pool")
	case in.Kind != "storage_volume" && in.Pool != "":
		return objectOut{}, sdk.Errorf("invalid_argument", "pool is for a storage_volume")
	case in.Kind == "storage_volume":
		path = strings.Replace(path, "%s", url.PathEscape(in.Pool), 1)
	}
	return s.get(ctx, "/1.0/"+path+"/"+url.PathEscape(in.Name))
}

func query(ctx sdk.Ctx, s *session, in queryIn) (objectOut, error) {
	if !strings.HasPrefix(in.Path, "/1.0") || strings.Contains(in.Path, "..") {
		return objectOut{}, sdk.Errorf("invalid_argument", "path %q: want a path of the API, such as /1.0/resources", in.Path)
	}
	return s.get(ctx, in.Path)
}

// get reads path in the endpoint's project. An object that is not there is
// not an error: Exists says so.
func (s *session) get(ctx context.Context, path string) (objectOut, error) {
	u, err := url.Parse(path)
	if err != nil {
		return objectOut{}, sdk.Errorf("invalid_argument", "path %q: %v", path, err)
	}
	q := u.Query()
	if !q.Has("project") {
		q.Set("project", s.project)
	}
	u.RawQuery = q.Encode()
	r, _, err := s.client(ctx).RawQuery(http.MethodGet, u.String(), nil, "")
	if api.StatusErrorCheck(err, http.StatusNotFound) {
		return objectOut{}, nil
	}
	if err != nil {
		return objectOut{}, sdk.Errorf("lxd", "lxd at %s: GET %s: %v", s.where, u.Path, err)
	}
	return objectOut{Exists: true, JSON: string(r.Metadata)}, nil
}
