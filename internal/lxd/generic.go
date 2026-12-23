package lxd

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/dihedron/sidereal/pkg/sdk"
)

type genericIn struct {
	Path string `sidereal:"path,required" doc:"a collection of the API, under /1.0, such as network-acls or networks/lxdbr0/forwards"`
	Name string `sidereal:"name,required" doc:"the name of the object, the last part of its path"`
	Body string `sidereal:"body" doc:"the object as JSON, as json.encode gives it; only its fields are compared, and changed with PATCH"`
	// Create holds what an object takes only when it is made, and gives back
	// under another name or not at all, such as the certificate of an identity.
	Create string `sidereal:"create_body" doc:"fields sent only when the object is created, as JSON; never compared or changed"`
	State  string `sidereal:"state,enum=present|absent,default=present" doc:"present or absent"`
}

// body reads the JSON object a course gives.
func body(text string) (map[string]any, error) {
	b := map[string]any{}
	if strings.TrimSpace(text) == "" {
		return b, nil
	}
	if err := json.Unmarshal([]byte(text), &b); err != nil {
		return nil, sdk.Errorf("invalid_argument", "body: want a JSON object: %v", err)
	}
	if b == nil {
		b = map[string]any{}
	}
	return b, nil
}

// subset says whether have has every field of want, with its value: objects
// are compared field by field, anything else as a whole.
func subset(want, have any) bool {
	w, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(want, have)
	}
	h, ok := have.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range w {
		if hv, ok := h[k]; !ok || !subset(v, hv) {
			return false
		}
	}
	return true
}

func (s *session) generic(ctx context.Context, in genericIn, write bool) (sdk.Plan[objectOut], error) {
	if strings.HasPrefix(in.Path, "/") || strings.Contains(in.Path, "..") || strings.ContainsAny(in.Path, "?#") {
		return sdk.Plan[objectOut]{}, sdk.Errorf("invalid_argument", "path %q: want a collection under /1.0, such as network-acls", in.Path)
	}
	want, err := body(in.Body)
	if err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	once, err := body(in.Create)
	if err != nil {
		return sdk.Plan[objectOut]{}, fmt.Errorf("create_body: %w", err)
	}
	collection := "/1.0/" + strings.TrimSuffix(in.Path, "/")
	at := collection + "/" + url.PathEscape(in.Name)
	title := in.Path + "/" + in.Name
	raw, etag, err := s.read(ctx, at)
	if err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	if raw == nil {
		if in.State == "absent" {
			return sdk.Plan[objectOut]{}, nil
		}
		create := maps.Clone(once)
		maps.Copy(create, want)
		create["name"] = in.Name
		if s.owner != "" {
			config, _ := create["config"].(map[string]any)
			config = maps.Clone(config)
			if config == nil {
				config = map[string]any{}
			}
			config[s.owner] = "yes"
			create["config"] = config
		}
		p := sdk.Plan[objectOut]{Changed: true, Diff: "+ " + title + "\n" + fields("+", create), Out: objectOut{Exists: true}}
		if !write {
			return p, nil
		}
		if err := s.write(ctx, http.MethodPost, collection, create, ""); err != nil {
			return p, fmt.Errorf("create %s: %w", title, err)
		}
		p.Out, err = s.get(ctx, at)
		return p, err
	}

	var have map[string]any
	if err := json.Unmarshal(raw, &have); err != nil {
		return sdk.Plan[objectOut]{}, sdk.Errorf("lxd", "lxd at %s: %s: %v", s.where, title, err)
	}
	var c current
	_ = json.Unmarshal(raw, &c) // the config, for the owner key; a body without one has none
	diff := ""
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if !subset(want[k], have[k]) {
			diff += fields("-", map[string]any{k: have[k]}) + fields("+", map[string]any{k: want[k]})
		}
	}
	switch {
	case in.State == "absent":
		diff = "- " + title + "\n"
	case diff == "":
		return sdk.Plan[objectOut]{Out: objectOut{Exists: true, JSON: string(raw)}}, nil
	default:
		diff = "~ " + title + "\n" + diff
	}
	if err := s.owns(title, c); err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	p := sdk.Plan[objectOut]{Changed: true, Diff: diff, Out: objectOut{Exists: in.State != "absent"}}
	if !write {
		return p, nil
	}
	if in.State == "absent" {
		if err := s.write(ctx, http.MethodDelete, at, nil, etag); err != nil {
			return p, fmt.Errorf("delete %s: %w", title, err)
		}
		return p, nil
	}
	patch := want
	if _, given := want["config"]; !given && have["config"] != nil {
		// LXD's PATCH handlers merge the config there is into the one given,
		// and panic when the body has none (networkACLPut, LXD 5.21 and
		// main): an empty config merges nothing.
		patch = maps.Clone(want)
		patch["config"] = map[string]any{}
	}
	if err := s.write(ctx, http.MethodPatch, at, patch, etag); err != nil {
		return p, fmt.Errorf("change %s: %w", title, err)
	}
	p.Out, err = s.get(ctx, at)
	return p, err
}

// fields shows the fields of an object, one line each, as JSON.
func fields(sign string, o map[string]any) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if k == "name" {
			continue
		}
		v, _ := json.Marshal(o[k])
		fmt.Fprintf(&b, "%s %s: %s\n", sign, k, v)
	}
	return b.String()
}

func genericOp() sdk.Operation {
	return keep("object", "Keep any object of the API created with POST, changed with PATCH and deleted with DELETE, such as a network ACL; only the fields of body are compared",
		func(ctx context.Context, s *session, in genericIn, write bool) (sdk.Plan[objectOut], error) {
			return s.generic(ctx, in, write)
		})
}
