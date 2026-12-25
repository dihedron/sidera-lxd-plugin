package lxd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidera/pkg/sdk"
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
	Kind string `sidera:"kind,required,enum=project|network|storage_pool|storage_volume|profile|instance" doc:"what to read"`
	Name string `sidera:"name,required" doc:"its name"`
	Pool string `sidera:"pool" doc:"the storage pool, for a storage_volume"`
}

type queryIn struct {
	Path string `sidera:"path,required" doc:"an API path such as /1.0/resources; read with GET in the endpoint's project"`
}

type objectOut struct {
	Exists bool   `sidera:"exists" doc:"the object is there"`
	JSON   string `sidera:"json,known_after_apply" doc:"the object as LXD gives it, for json.decode"`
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
	raw, _, err := s.read(ctx, path)
	if err != nil || raw == nil {
		return objectOut{}, err
	}
	return objectOut{Exists: true, JSON: string(raw)}, nil
}

// read gives the object at path, nil if there is none, and its ETag.
func (s *session) read(ctx context.Context, path string) (json.RawMessage, string, error) {
	u, err := s.at(path)
	if err != nil {
		return nil, "", err
	}
	r, etag, err := s.client(ctx).RawQuery(http.MethodGet, u, nil, "")
	if api.StatusErrorCheck(err, http.StatusNotFound) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", sdk.Errorf("lxd", "lxd at %s: GET %s: %v", s.where, path, err)
	}
	return r.Metadata, etag, nil
}

// at adds the endpoint's project to path, unless it names one.
func (s *session) at(path string) (string, error) {
	u, err := url.Parse(path)
	if err != nil {
		return "", sdk.Errorf("invalid_argument", "path %q: %v", path, err)
	}
	q := u.Query()
	if !q.Has("project") {
		q.Set("project", s.project)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
