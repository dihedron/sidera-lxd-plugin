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
	"time"

	lxdclient "github.com/canonical/lxd/client"
	"github.com/canonical/lxd/shared/api"
	"github.com/dihedron/sidera/pkg/sdk"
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
	Instance string `sidera:"instance,required" doc:"the instance"`
	Name     string `sidera:"name,required" doc:"the name of the snapshot"`
	State    string `sidera:"state,enum=present|absent,default=present" doc:"present or absent"`
	Stateful bool   `sidera:"stateful" doc:"keep the memory of a running instance too"`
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
	Instance string `sidera:"instance,required" doc:"the instance"`
	Snapshot string `sidera:"snapshot,required" doc:"the snapshot to go back to"`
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
	Instance  string                `sidera:"instance,required" doc:"the instance; a virtual machine needs lxd-agent"`
	Argv      []string              `sidera:"argv,required" doc:"the command and its arguments; no shell, unless argv names one"`
	Env       map[string]string     `sidera:"env" doc:"environment variables"`
	SecretEnv map[string]sdk.Secret `sidera:"secret_env" doc:"environment variables whose values are secrets"`
	User      *int                  `sidera:"user" doc:"the uid to run as (default 0)"`
	Group     *int                  `sidera:"group" doc:"the gid to run as (default 0)"`
	Cwd       string                `sidera:"cwd" doc:"the directory to run in"`
	MaxOutput int                   `sidera:"max_output,default=1048576" doc:"bytes kept of stdout and of stderr each; beyond, truncated is set"`
}

type execOut struct {
	RC        int    `sidera:"rc" doc:"the exit status"`
	Stdout    string `sidera:"stdout" doc:"the standard output"`
	Stderr    string `sidera:"stderr" doc:"the standard error"`
	Truncated bool   `sidera:"truncated" doc:"stdout or stderr was longer than max_output"`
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL+u, nil)
	if err != nil {
		return "", false, fmt.Errorf("log %s: %w", log, err)
	}
	resp, err := c.DoHTTP(req) // which adds a bearer token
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
	Instance   string     `sidera:"instance,required" doc:"the instance; a virtual machine needs lxd-agent"`
	Path       string     `sidera:"path,required" doc:"an absolute path in the instance"`
	Data       *string    `sidera:"data" doc:"the content"`
	SecretData sdk.Secret `sidera:"secret_data" doc:"the content, when it is a secret: no diff shows it"`
	Mode       string     `sidera:"mode,default=0644" doc:"octal"`
	UID        int        `sidera:"uid" doc:"the owner (default 0)"`
	GID        int        `sidera:"gid" doc:"the group (default 0)"`
}

type fileOut struct {
	Content string `sidera:"content" doc:"the content (empty from file_put)"`
	Mode    string `sidera:"mode" doc:"octal"`
	UID     int    `sidera:"uid" doc:"the owner"`
	GID     int    `sidera:"gid" doc:"the group"`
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
	start := time.Now()
	err = s.client(ctx).CreateInstanceFile(in.Instance, in.Path, lxdclient.InstanceFileArgs{
		Content: bytes.NewReader(content), UID: int64(in.UID), GID: int64(in.GID), Mode: int(mode), Type: "file",
		UIDModifyExisting: true, GIDModifyExisting: true, ModeModifyExisting: true,
	})
	fileAsked(ctx, "POST", in.Instance, in.Path, fmt.Sprintf("%d bytes, mode %s, owner %d:%d", len(content), out.Mode, in.UID, in.GID), "", start, err)
	if err != nil {
		return p, sdk.Errorf("lxd", "lxd at %s: write %s: %v", s.where, title, err)
	}
	return p, nil
}

type fileGetIn struct {
	Instance string `sidera:"instance,required" doc:"the instance; a virtual machine needs lxd-agent"`
	Path     string `sidera:"path,required" doc:"an absolute path in the instance"`
	MaxBytes int    `sidera:"max_bytes,default=1048576" doc:"a longer file is an error"`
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

// fileAsked reports a request to LXD's file API. The client sends these without
// the context of the operation, so that the recorder does not see them. Of the
// content there is only the size: it may be a secret.
func fileAsked(ctx context.Context, method, instance, name, request, response string, start time.Time, err error) {
	result := "done"
	if err != nil {
		result = "failed"
	}
	sdk.Ctx{Context: ctx}.Report(sdk.Text{
		Title:   method + " /1.0/instances/" + instance + "/files?path=" + name,
		Request: request, Response: response, Result: result, Took: time.Since(start), Err: err,
	})
}

// getFile is GetInstanceFile, tried again when LXD fails for a reason other
// than a missing file: under load its forkfile now and then drops the
// connection (connection reset by peer), and a fleet of many instances
// reads many files.
func (s *session) getFile(ctx context.Context, instance, name string) (io.ReadCloser, *lxdclient.InstanceFileResponse, error) {
	const tries = 3
	for i := 1; ; i++ {
		start, answer := time.Now(), ""
		r, resp, err := s.client(ctx).GetInstanceFile(instance, name)
		if err == nil {
			answer = fmt.Sprintf("a %s, mode %04o, owner %d:%d", resp.Type, resp.Mode, resp.UID, resp.GID)
		}
		fileAsked(ctx, "GET", instance, name, "", answer, start, err)
		if err == nil || i == tries || api.StatusErrorCheck(err, http.StatusNotFound) {
			return r, resp, err
		}
		select {
		case <-ctx.Done():
			return nil, nil, err
		case <-time.After(time.Duration(i) * 200 * time.Millisecond):
		}
	}
}

// file reads at most limit bytes of a file of an instance; nil if there is
// none.
func (s *session) file(ctx context.Context, instance, name string, limit int) (*file, error) {
	r, resp, err := s.getFile(ctx, instance, name)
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
		keep("snapshot", func(ctx context.Context, s *session, in snapshotIn, write bool) (sdk.Plan[objectOut], error) {
			return s.snapshot(ctx, in, write)
		}),
		sdk.APIOp[*session, restoreIn, doneOut]{Name: "restore", Doc: doc("restore"), Apply: restore},
		sdk.APIOp[*session, execIn, execOut]{Name: "exec", Doc: doc("exec"), Apply: execute},
		sdk.APIOp[*session, execIn, execOut]{Name: "exec_query", Doc: doc("exec_query"), Effect: sdk.Reads, Claimed: true, Check: execQuery},
		keep("file_put", func(ctx context.Context, s *session, in filePutIn, write bool) (sdk.Plan[fileOut], error) {
			return s.filePut(ctx, in, write)
		}),
		reader("file_get", fileGet),
		genericOp(),
	}
}
