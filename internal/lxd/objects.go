package lxd

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// want is what a course asks of one object: a project, network, storage pool,
// storage volume or profile. Every kind is read with GET, created with POST,
// changed with PUT and deleted with DELETE.
type want struct {
	kind        string // for messages: "project"
	collection  string // "/1.0/projects"
	name        string
	present     bool
	exact       bool
	description *string                      // nil: as it is
	config      map[string]string            // keys to set
	devices     map[string]map[string]string // profiles and instances: devices to set
	profiles    []string                     // instances: the profiles, in order; nil keeps them
	carry       []string                     // top-level fields a PUT must give back as they are
	fixed       []fixed                      // what only the creation sets
	extra       map[string]any               // more fields of the creation
	uncreatable string                       // why the object cannot be created, if it cannot
}

// fixed is a field that only the creation sets: a top-level field of the
// object, or a key of its config ("config.source").
type fixed struct {
	arg, field, value string
	prefix            bool // value is a prefix of the field, as a short fingerprint
}

func (f fixed) differs(have string) bool {
	if f.prefix {
		return !strings.HasPrefix(have, f.value)
	}
	return have != f.value
}

// current is the part of an object that the operations compare.
type current struct {
	Description string                       `json:"description"`
	Config      map[string]string            `json:"config"`
	Devices     map[string]map[string]string `json:"devices"`
	Profiles    []string                     `json:"profiles"`
	StatusCode  api.StatusCode               `json:"status_code"`
	raw         map[string]any
}

func (c current) field(name string) string {
	if k, ok := strings.CutPrefix(name, "config."); ok {
		return c.Config[k]
	}
	v, _ := c.raw[name].(string)
	return v
}

// reconcile brings the object to what w asks, or, without write, says what
// it would change.
func (s *session) reconcile(ctx context.Context, w want, write bool) (sdk.Plan[objectOut], error) {
	path := w.collection + "/" + url.PathEscape(w.name)
	raw, etag, err := s.read(ctx, path)
	if err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	title := w.kind + " " + w.name
	switch {
	case raw == nil && !w.present:
		return sdk.Plan[objectOut]{}, nil

	case raw == nil && w.uncreatable != "":
		return sdk.Plan[objectOut]{}, sdk.Errorf("invalid_argument", "%s does not exist: %s", title, w.uncreatable)

	case raw == nil:
		body := w.creation(s.owner)
		p := sdk.Plan[objectOut]{Changed: true, Diff: "+ " + title + "\n" + creationDiff(body), Out: objectOut{Exists: true}}
		if !write {
			return p, nil
		}
		if err := s.write(ctx, http.MethodPost, w.collection, body, ""); err != nil {
			return p, fmt.Errorf("create %s: %w", title, err)
		}
		p.Out, err = s.get(ctx, path)
		return p, err
	}

	var c current
	if err := json.Unmarshal(raw, &c); err != nil {
		return sdk.Plan[objectOut]{}, sdk.Errorf("lxd", "lxd at %s: %s: %v", s.where, title, err)
	}
	if err := json.Unmarshal(raw, &c.raw); err != nil {
		return sdk.Plan[objectOut]{}, sdk.Errorf("lxd", "lxd at %s: %s: %v", s.where, title, err)
	}
	if !w.present {
		if err := s.owns(title, c); err != nil {
			return sdk.Plan[objectOut]{}, err
		}
		p := sdk.Plan[objectOut]{Changed: true, Diff: "- " + title + "\n"}
		if write {
			if err := s.write(ctx, http.MethodDelete, path, nil, etag); err != nil {
				return p, fmt.Errorf("delete %s: %w", title, err)
			}
		}
		return p, nil
	}
	for _, f := range w.fixed {
		if f.value != "" && f.differs(c.field(f.field)) {
			return sdk.Plan[objectOut]{}, sdk.Errorf("precondition", "%s: %s is %q, not %q, and only its creation sets it: delete it first to make it anew", title, f.arg, c.field(f.field), f.value)
		}
	}
	put, diff := w.update(c, s.owner)
	if diff == "" {
		return sdk.Plan[objectOut]{Out: objectOut{Exists: true, JSON: string(raw)}}, nil
	}
	if err := s.owns(title, c); err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	p := sdk.Plan[objectOut]{Changed: true, Diff: "~ " + title + "\n" + diff, Out: objectOut{Exists: true}}
	if !write {
		return p, nil
	}
	if err := s.write(ctx, http.MethodPut, path, put, etag); err != nil {
		return p, fmt.Errorf("change %s: %w", title, err)
	}
	p.Out, err = s.get(ctx, path)
	return p, err
}

// owns refuses to change what lacks the endpoint's owner key.
func (s *session) owns(title string, c current) error {
	if s.owner == "" || c.Config[s.owner] == "yes" {
		return nil
	}
	return sdk.Errorf("precondition", "%s lacks %s=yes: the course does not own it, so it neither changes nor deletes it", title, s.owner)
}

// creation is the body of the POST that makes the object.
func (w want) creation(owner string) map[string]any {
	config := maps.Clone(w.config)
	if config == nil {
		config = map[string]string{}
	}
	body := map[string]any{"name": w.name, "config": config}
	maps.Copy(body, w.extra)
	if w.description != nil {
		body["description"] = *w.description
	}
	if w.devices != nil {
		body["devices"] = w.devices
	}
	if w.profiles != nil {
		body["profiles"] = w.profiles
	}
	for _, f := range w.fixed {
		if f.value == "" || f.prefix {
			continue
		}
		if k, ok := strings.CutPrefix(f.field, "config."); ok {
			config[k] = f.value
		} else {
			body[f.field] = f.value
		}
	}
	if owner != "" {
		config[owner] = "yes"
	}
	return body
}

// update is the body of the PUT that gives the object what w asks, and the
// difference, empty if there is none. Without exact, keys the course does not
// give stay as they are; with it, they go, except the owner key, the keys
// that only the creation sets and LXD's own (volatile.*).
func (w want) update(c current, owner string) (map[string]any, string) {
	var diff strings.Builder
	description := c.Description
	if w.description != nil && *w.description != c.Description {
		description = *w.description
		fmt.Fprintf(&diff, "- description: %s\n+ description: %s\n", c.Description, description)
	}
	keep := func(k string) bool {
		if !w.exact || k == owner || strings.HasPrefix(k, "volatile.") || strings.HasPrefix(k, "image.") {
			return true
		}
		return slices.ContainsFunc(w.fixed, func(f fixed) bool { return f.field == "config."+k })
	}
	config := merge(c.Config, settled(w.config, c.Config), keep, "config.", func(v string) string { return v }, &diff)
	body := map[string]any{"description": description, "config": config}
	for _, f := range w.carry {
		if v, ok := c.raw[f]; ok {
			body[f] = v
		}
	}
	if w.profiles != nil {
		body["profiles"] = w.profiles
		if have := strings.Join(c.Profiles, ", "); have != strings.Join(w.profiles, ", ") {
			fmt.Fprintf(&diff, "- profiles: %s\n+ profiles: %s\n", have, strings.Join(w.profiles, ", "))
		}
	}
	if w.devices != nil {
		body["devices"] = merge(c.Devices, w.devices, func(string) bool { return !w.exact }, "devices.", device, &diff)
	}
	return body, diff.String()
}

// merge gives have with the keys of set, less those keep refuses, and writes
// the difference to diff.
// settled gives the config asked for, where an address asked as "auto" is
// the one LXD chose: it replaces auto with an address of its own, and auto
// set again would make it choose another one.
func settled(want, have map[string]string) map[string]string {
	out := maps.Clone(want)
	for k, v := range want {
		if v == "auto" && strings.HasSuffix(k, ".address") && have[k] != "" && have[k] != "none" {
			out[k] = have[k]
		}
	}
	return out
}

func merge[V any](have, set map[string]V, keep func(string) bool, prefix string, show func(V) string, diff *strings.Builder) map[string]V {
	out := map[string]V{}
	for _, k := range slices.Sorted(maps.Keys(have)) {
		v, given := set[k]
		switch {
		case given:
			out[k] = v
			if show(v) != show(have[k]) {
				fmt.Fprintf(diff, "- %s%s: %s\n+ %s%s: %s\n", prefix, k, show(have[k]), prefix, k, show(v))
			}
		case keep(k):
			out[k] = have[k]
		default:
			fmt.Fprintf(diff, "- %s%s: %s\n", prefix, k, show(have[k]))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(set)) {
		if _, ok := have[k]; !ok {
			out[k] = set[k]
			fmt.Fprintf(diff, "+ %s%s: %s\n", prefix, k, show(set[k]))
		}
	}
	return out
}

// device shows a device in one line, its keys in order.
func device(d map[string]string) string {
	parts := make([]string, 0, len(d))
	for _, k := range slices.Sorted(maps.Keys(d)) {
		parts = append(parts, k+"="+d[k])
	}
	return strings.Join(parts, " ")
}

// creationDiff shows the body of a creation, one line a field.
func creationDiff(body map[string]any) string {
	var diff strings.Builder
	for _, k := range slices.Sorted(maps.Keys(body)) {
		switch v := body[k].(type) {
		case map[string]string:
			for _, kk := range slices.Sorted(maps.Keys(v)) {
				fmt.Fprintf(&diff, "+ %s.%s: %s\n", k, kk, v[kk])
			}
		case []string:
			fmt.Fprintf(&diff, "+ %s: %s\n", k, strings.Join(v, ", "))
		case map[string]map[string]string:
			for _, kk := range slices.Sorted(maps.Keys(v)) {
				fmt.Fprintf(&diff, "+ %s.%s: %s\n", k, kk, device(v[kk]))
			}
		default:
			if k != "name" {
				fmt.Fprintf(&diff, "+ %s: %v\n", k, v)
			}
		}
	}
	return diff.String()
}

// write sends a change, with the ETag of what was read, and waits for it if
// LXD runs it in the background.
func (s *session) write(ctx context.Context, method, path string, body any, etag string) error {
	_, err := s.do(ctx, method, path, body, etag)
	return err
}

// do is write, and gives the metadata of LXD's background operation, if
// there is one: on an error too, when the operation failed.
func (s *session) do(ctx context.Context, method, path string, body any, etag string) (map[string]any, error) {
	u, err := s.at(path)
	if err != nil {
		return nil, err
	}
	c := s.client(ctx)
	var metadata map[string]any
	r, _, err := c.RawQuery(method, u, body, etag)
	if err == nil && r.Type == api.AsyncResponse {
		var op *api.Operation
		if op, err = r.MetadataAsOperation(); err == nil {
			id := op.ID
			if op, _, err = c.GetOperationWait(id, -1); err == nil && op.StatusCode != api.Success {
				err = fmt.Errorf("%s", op.Err)
			}
			if err == nil {
				metadata = op.Metadata
			} else if failed, _, gerr := c.GetOperation(id); gerr == nil {
				// LXD answers the wait for a failed operation with its
				// error; the operation keeps its metadata: exec's status
				metadata = failed.Metadata
			}
		}
	}
	switch {
	case err == nil:
		return metadata, nil
	case api.StatusErrorCheck(err, http.StatusPreconditionFailed):
		return nil, sdk.Errorf("concurrent_modification", "lxd at %s: %s %s: changed by someone else since it was read: %v", s.where, method, path, err)
	case api.StatusErrorCheck(err, http.StatusConflict):
		return nil, sdk.Errorf("concurrent_modification", "lxd at %s: %s %s: made by someone else since it was read: %v", s.where, method, path, err)
	}
	return metadata, sdk.Errorf("lxd", "lxd at %s: %s %s: %v", s.where, method, path, err)
}
