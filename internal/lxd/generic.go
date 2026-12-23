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
	Body string `sidereal:"body" doc:"the object as JSON, as json.encode gives it; only its fields are compared, and changed with PUT"`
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
// are compared field by field, lists element by element in any order (LXD
// sorts some, such as the permissions of a group), anything else as a whole.
func subset(want, have any) bool {
	switch w := want.(type) {
	case map[string]any:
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
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return false
		}
		// shortcut: greedy, so elements that match several others may show a
		// change there is none (the PUT is then a no-op), fine for LXD's lists.
		used := make([]bool, len(h))
	next:
		for _, v := range w {
			for i, hv := range h {
				if !used[i] && subset(v, hv) {
					used[i] = true
					continue next
				}
			}
			return false
		}
		return true
	}
	return reflect.DeepEqual(want, have)
}

// overlay gives have with the fields of want put in: objects are merged field
// by field, anything else is taken from want.
func overlay(have, want map[string]any) map[string]any {
	out := maps.Clone(have)
	for k, v := range want {
		w, ok := v.(map[string]any)
		h, isMap := out[k].(map[string]any)
		if ok && isMap {
			out[k] = overlay(h, w)
			continue
		}
		out[k] = v
	}
	return out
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
	// PUT, not PATCH: LXD's PATCH of a group adds permissions (and 5.21
	// drops those it has), so only a whole object sets a field.
	if err := s.write(ctx, http.MethodPut, at, overlay(have, want), etag); err != nil {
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
	return keep("object", "Keep any object of the API created with POST, changed with PUT and deleted with DELETE, such as a network ACL; only the fields of body are compared",
		func(ctx context.Context, s *session, in genericIn, write bool) (sdk.Plan[objectOut], error) {
			return s.generic(ctx, in, write)
		})
}
