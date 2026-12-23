package lxd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	lxdclient "github.com/canonical/lxd/client"
	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// owned reads an instance the course acts on: it must exist and, with an
// owner key, carry it.
func (s *session) owned(ctx context.Context, name string) error {
	c, err := s.current(ctx, "/1.0/instances/"+url.PathEscape(name))
	switch {
	case err != nil:
		return err
	case c == nil:
		return sdk.Errorf("not_found", "instance %s does not exist in project %s", name, s.project)
	}
	return s.owns("instance "+name, *c)
}

type snapshotIn struct {
	Instance string `sidereal:"instance,required"`
	Name     string `sidereal:"name,required"`
	State    string `sidereal:"state,enum=present|absent,default=present" doc:"present or absent"`
	Stateful bool   `sidereal:"stateful" doc:"keep the memory of a running instance too"`
}

func (s *session) snapshot(ctx context.Context, in snapshotIn, write bool) (sdk.Plan[objectOut], error) {
	collection := "/1.0/instances/" + url.PathEscape(in.Instance) + "/snapshots"
	at := collection + "/" + url.PathEscape(in.Name)
	title := "snapshot " + in.Instance + "/" + in.Name
	have, err := s.get(ctx, at)
	if err != nil || have.Exists == (in.State == "present") {
		return sdk.Plan[objectOut]{Out: have}, err
	}
	if err := s.owned(ctx, in.Instance); err != nil {
		return sdk.Plan[objectOut]{}, err
	}
	if in.State == "absent" {
		p := sdk.Plan[objectOut]{Changed: true, Diff: "- " + title + "\n"}
		if write {
			if err := s.write(ctx, http.MethodDelete, at, nil, ""); err != nil {
				return p, fmt.Errorf("delete %s: %w", title, err)
			}
		}
		return p, nil
	}
	p := sdk.Plan[objectOut]{Changed: true, Diff: "+ " + title + "\n", Out: objectOut{Exists: true}}
	if !write {
		return p, nil
	}
	if err := s.write(ctx, http.MethodPost, collection, map[string]any{"name": in.Name, "stateful": in.Stateful}, ""); err != nil {
		return p, fmt.Errorf("create %s: %w", title, err)
	}
	p.Out, err = s.get(ctx, at)
	return p, err
}

type restoreIn struct {
	Instance string `sidereal:"instance,required"`
	Snapshot string `sidereal:"snapshot,required"`
}

type doneOut struct{}

func restore(ctx sdk.Ctx, s *session, in restoreIn, _ sdk.Plan[doneOut]) (doneOut, error) {
	if err := s.owned(ctx, in.Instance); err != nil {
		return doneOut{}, err
	}
	at := "/1.0/instances/" + url.PathEscape(in.Instance)
	if snap, err := s.get(ctx, at+"/snapshots/"+url.PathEscape(in.Snapshot)); err != nil || !snap.Exists {
		if err == nil {
			err = sdk.Errorf("not_found", "instance %s has no snapshot %s", in.Instance, in.Snapshot)
		}
		return doneOut{}, err
	}
	if err := s.write(ctx, http.MethodPut, at, map[string]any{"restore": in.Snapshot}, ""); err != nil {
		return doneOut{}, fmt.Errorf("restore instance %s to %s: %w", in.Instance, in.Snapshot, err)
	}
	return doneOut{}, nil
}

type execIn struct {
	Instance  string                `sidereal:"instance,required"`
	Argv      []string              `sidereal:"argv,required" doc:"the command and its arguments; no shell, unless argv names one"`
	Env       map[string]string     `sidereal:"env" doc:"environment variables"`
	SecretEnv map[string]sdk.Secret `sidereal:"secret_env" doc:"environment variables whose values are secrets"`
	User      *int                  `sidereal:"user" doc:"the uid to run as (default 0)"`
	Group     *int                  `sidereal:"group" doc:"the gid to run as (default 0)"`
	Cwd       string                `sidereal:"cwd" doc:"the directory to run in"`
	MaxOutput int                   `sidereal:"max_output,default=1048576" doc:"bytes kept of stdout and of stderr each; beyond, truncated is set"`
}

type execOut struct {
	RC        int    `sidereal:"rc" doc:"the exit status"`
	Stdout    string `sidereal:"stdout"`
	Stderr    string `sidereal:"stderr"`
	Truncated bool   `sidereal:"truncated" doc:"stdout or stderr was longer than max_output"`
}

// execQuery runs a command that only looks: its plan changes nothing.
func execQuery(ctx sdk.Ctx, s *session, in execIn) (sdk.Plan[execOut], error) {
	out, err := execute(ctx, s, in, sdk.Plan[execOut]{})
	return sdk.Plan[execOut]{Out: out}, err
}

func execute(ctx sdk.Ctx, s *session, in execIn, _ sdk.Plan[execOut]) (execOut, error) {
	if len(in.Argv) == 0 || in.MaxOutput < 0 {
		return execOut{}, sdk.Errorf("invalid_argument", "argv: give the command to run; max_output: not negative")
	}
	if err := s.owned(ctx, in.Instance); err != nil {
		return execOut{}, err
	}
	env := map[string]string{}
	for k, v := range in.Env {
		env[k] = v
	}
	for k, v := range in.SecretEnv {
		env[k] = string(v)
	}
	req := api.InstanceExecPost{Command: in.Argv, Environment: env, RecordOutput: true, Cwd: in.Cwd}
	for _, id := range []struct {
		v  *int
		to *uint32
	}{{in.User, &req.User}, {in.Group, &req.Group}} {
		if id.v != nil {
			if *id.v < 0 {
				return execOut{}, sdk.Errorf("invalid_argument", "user and group: not negative")
			}
			*id.to = uint32(*id.v) //nolint:gosec // checked above
		}
	}
	at := "/1.0/instances/" + url.PathEscape(in.Instance)
	metadata, err := s.do(ctx, http.MethodPost, at+"/exec", req, "")
	if rc, _ := metadata["return"].(float64); err != nil && rc != 126 && rc != 127 {
		// Never the argv or the environment: they may carry secrets.
		return execOut{}, fmt.Errorf("exec in instance %s: %w", in.Instance, err)
	}
	// LXD fails the operation of a command that exits with 127 or 126, as
	// if it were not found or not executable; a shell's script may end so
	// too: the status says it.
	out := execOut{RC: -1}
	if rc, ok := metadata["return"].(float64); ok {
		out.RC = int(rc)
	}
	logs, _ := metadata["output"].(map[string]any)
	for fd, to := range map[string]*string{"1": &out.Stdout, "2": &out.Stderr} {
		log, _ := logs[fd].(string)
		if log == "" {
			continue
		}
		text, truncated, err := s.logfile(ctx, at, log, in.MaxOutput)
		if err != nil {
			return out, fmt.Errorf("exec in instance %s: %w", in.Instance, err)
		}
		*to, out.Truncated = text, out.Truncated || truncated
	}
	return out, nil
}

// logfile reads at most limit bytes of a log of exec, at the path LXD gave,
// and deletes it.
func (s *session) logfile(ctx context.Context, instance, log string, limit int) (string, bool, error) {
	if !strings.HasPrefix(log, instance+"/logs/") || strings.Contains(log, "..") {
		return "", false, sdk.Errorf("lxd", "lxd at %s: a log of exec outside the instance: %q", s.where, log)
	}
	u, err := s.at(log)
	if err != nil {
		return "", false, err
	}
	c := s.client(ctx)
	info, err := c.GetConnectionInfo()
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	h, err := c.GetHTTPClient()
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL+u, nil)
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	resp, err := h.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", false, sdk.Errorf("lxd", "lxd at %s: GET %s: %s", s.where, log, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	if err := s.write(ctx, http.MethodDelete, log, nil, ""); err != nil {
		return "", false, err
	}
	if len(b) > limit {
		return string(b[:limit]), true, nil
	}
	return string(b), false, nil
}

type filePutIn struct {
	Instance   string     `sidereal:"instance,required"`
	Path       string     `sidereal:"path,required" doc:"an absolute path in the instance"`
	Data       *string    `sidereal:"data" doc:"the content"`
	SecretData sdk.Secret `sidereal:"secret_data" doc:"the content, when it is a secret: no diff shows it"`
	Mode       string     `sidereal:"mode,default=0644" doc:"octal"`
	UID        int        `sidereal:"uid"`
	GID        int        `sidereal:"gid"`
}

type fileOut struct {
	Content string `sidereal:"content" doc:"the content (empty from file_put)"`
	Mode    string `sidereal:"mode" doc:"octal"`
	UID     int    `sidereal:"uid"`
	GID     int    `sidereal:"gid"`
}

func (s *session) filePut(ctx context.Context, in filePutIn, write bool) (sdk.Plan[fileOut], error) {
	mode, err := strconv.ParseUint(in.Mode, 8, 32)
	switch {
	case err != nil || mode > 0o7777:
		return sdk.Plan[fileOut]{}, sdk.Errorf("invalid_argument", "mode %q: want octal, such as 0644", in.Mode)
	case !path.IsAbs(in.Path):
		return sdk.Plan[fileOut]{}, sdk.Errorf("invalid_argument", "path %q: want an absolute path", in.Path)
	case (in.Data == nil) == (in.SecretData == nil):
		return sdk.Plan[fileOut]{}, sdk.Errorf("invalid_argument", "give data or secret_data, not both")
	}
	content := []byte(in.SecretData)
	if in.Data != nil {
		content = []byte(*in.Data)
	}
	out := fileOut{Mode: fmt.Sprintf("%04o", mode), UID: in.UID, GID: in.GID}
	title := "file " + in.Instance + ":" + in.Path
	have, err := s.file(ctx, in.Instance, in.Path, len(content))
	if err != nil {
		return sdk.Plan[fileOut]{}, err
	}
	diff := ""
	if have == nil {
		diff = fmt.Sprintf("+ %s (%d bytes, %s, %d:%d)\n", title, len(content), out.Mode, in.UID, in.GID)
	} else {
		if have.truncated || !bytes.Equal(have.content, content) {
			diff += fmt.Sprintf("~ content: %d bytes\n", len(content))
		}
		for _, f := range [][3]string{
			{"mode", have.Mode, out.Mode},
			{"uid", strconv.Itoa(have.UID), strconv.Itoa(in.UID)},
			{"gid", strconv.Itoa(have.GID), strconv.Itoa(in.GID)},
		} {
			if f[1] != f[2] {
				diff += fmt.Sprintf("- %s: %s\n+ %s: %s\n", f[0], f[1], f[0], f[2])
			}
		}
		if diff != "" {
			diff = "~ " + title + "\n" + diff
		}
	}
	p := sdk.Plan[fileOut]{Changed: diff != "", Diff: diff, Out: out}
	if !p.Changed || !write {
		return p, nil
	}
	if err := s.owned(ctx, in.Instance); err != nil {
		return sdk.Plan[fileOut]{}, err
	}
	err = s.client(ctx).CreateInstanceFile(in.Instance, in.Path, lxdclient.InstanceFileArgs{
		Content: bytes.NewReader(content), UID: int64(in.UID), GID: int64(in.GID), Mode: int(mode), Type: "file",
		UIDModifyExisting: true, GIDModifyExisting: true, ModeModifyExisting: true,
	})
	if err != nil {
		return p, sdk.Errorf("lxd", "lxd at %s: write %s: %v", s.where, title, err)
	}
	return p, nil
}

type fileGetIn struct {
	Instance string `sidereal:"instance,required"`
	Path     string `sidereal:"path,required" doc:"an absolute path in the instance"`
	MaxBytes int    `sidereal:"max_bytes,default=1048576" doc:"a longer file is an error"`
}

func fileGet(ctx sdk.Ctx, s *session, in fileGetIn) (fileOut, error) {
	if !path.IsAbs(in.Path) || in.MaxBytes < 0 {
		return fileOut{}, sdk.Errorf("invalid_argument", "path %q: want an absolute path; max_bytes: not negative", in.Path)
	}
	f, err := s.file(ctx, in.Instance, in.Path, in.MaxBytes)
	switch {
	case err != nil:
		return fileOut{}, err
	case f == nil:
		return fileOut{}, sdk.Errorf("not_found", "instance %s has no file %s", in.Instance, in.Path)
	case f.truncated:
		return fileOut{}, sdk.Errorf("precondition", "instance %s: %s is longer than max_bytes (%d)", in.Instance, in.Path, in.MaxBytes)
	}
	f.Content = string(f.content)
	return f.fileOut, nil
}

type file struct {
	fileOut
	content   []byte
	truncated bool // longer than asked
}

// file reads at most limit bytes of a file of an instance; nil if there is
// none.
func (s *session) file(ctx context.Context, instance, name string, limit int) (*file, error) {
	r, resp, err := s.client(ctx).GetInstanceFile(instance, name)
	if api.StatusErrorCheck(err, http.StatusNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, sdk.Errorf("lxd", "lxd at %s: read %s in instance %s: %v", s.where, name, instance, err)
	}
	defer func() { _ = r.Close() }()
	if resp.Type != "file" {
		return nil, sdk.Errorf("precondition", "instance %s: %s is a %s, not a file", instance, name, resp.Type)
	}
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, sdk.Errorf("lxd", "lxd at %s: read %s in instance %s: %v", s.where, name, instance, err)
	}
	f := &file{fileOut: fileOut{Mode: fmt.Sprintf("%04o", resp.Mode), UID: int(resp.UID), GID: int(resp.GID)}, content: b}
	if len(b) > limit {
		f.content, f.truncated = b[:limit], true
	}
	return f, nil
}

// insideOps are the operations on snapshots and inside instances.
func insideOps() []sdk.Operation {
	return []sdk.Operation{
		keep("snapshot", "Keep a snapshot of an instance, or absent", func(ctx context.Context, s *session, in snapshotIn, write bool) (sdk.Plan[objectOut], error) {
			return s.snapshot(ctx, in, write)
		}),
		sdk.APIOp[*session, restoreIn, doneOut]{Name: "restore", Doc: "Return an instance to a snapshot", Apply: restore},
		sdk.APIOp[*session, execIn, execOut]{Name: "exec", Doc: "Run a command in an instance through LXD, not SSH, and give its status and output", Apply: execute},
		sdk.APIOp[*session, execIn, execOut]{
			Name: "exec_query", Doc: "Run a command that only looks, such as cloud-init status, in an instance through LXD; it never counts as a change", Idempotent: true,
			Check: execQuery,
			// never called: Check finds no change
			Apply: execute,
		},
		keep("file_put", "Write a file in an instance, if its content, mode or owner differ", func(ctx context.Context, s *session, in filePutIn, write bool) (sdk.Plan[fileOut], error) {
			return s.filePut(ctx, in, write)
		}),
		reader("file_get", "Read a file of an instance, such as a host key", fileGet),
		genericOp(),
	}
}
