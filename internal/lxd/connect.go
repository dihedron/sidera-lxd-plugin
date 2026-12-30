package lxd

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	lxdclient "github.com/canonical/lxd/client"
	"github.com/dihedron/sidera/pkg/sdk"
)

// sockets are where LXD listens when the course names no socket: the snap's,
// then a package's. The plugin starts with an empty environment, so LXD_DIR
// and LXD_SOCKET are not read.
var sockets = []string{"/var/snap/lxd/common/lxd/unix.socket", "/var/lib/lxd/unix.socket"}

type connectIn struct {
	Socket     string     `sidera:"socket" doc:"the Unix socket of a local LXD; default: the snap's, then /var/lib/lxd/unix.socket"`
	URL        string     `sidera:"url" doc:"https://HOST:PORT of a remote LXD, instead of the socket"`
	ClientCert sdk.Secret `sidera:"client_cert" doc:"PEM certificate the remote LXD trusts, such as secret(\"file:certs/client.crt\")"`
	ClientKey  sdk.Secret `sidera:"client_key" doc:"its PEM private key"`
	Token      sdk.Secret `sidera:"token" doc:"a bearer token of LXD 6 or later, such as secret(\"env:LXD_TOKEN\"), instead of client_cert and client_key"`
	ServerCert sdk.Secret `sidera:"server_cert" doc:"PEM certificate of the remote LXD: the only one accepted"`
	Project    string     `sidera:"project,default=default" doc:"the project of every operation"`
	Owner      string     `sidera:"owner" doc:"a config key, such as user.managed-by-sidera: set on what the plugin creates; what lacks it is never changed or deleted"`
}

// session is one endpoint: a connection to one LXD, in one project.
type session struct {
	c       lxdclient.InstanceServer
	project string
	owner   string
	where   string // the socket or the URL, for errors
}

func connect(ctx context.Context, in connectIn) (*session, error) {
	if in.Owner != "" && !strings.HasPrefix(in.Owner, "user.") {
		return nil, sdk.Errorf("invalid_argument", "owner %q: want a key that starts with user.", in.Owner)
	}
	var (
		c     lxdclient.InstanceServer
		where string
		err   error
	)
	if in.URL != "" {
		if in.Socket != "" {
			return nil, sdk.Errorf("invalid_argument", "socket and url: give one of them")
		}
		where = in.URL
		if c, err = remote(ctx, in); err != nil {
			return nil, err
		}
	} else {
		if len(in.ClientCert)+len(in.ClientKey)+len(in.Token)+len(in.ServerCert) > 0 {
			return nil, sdk.Errorf("invalid_argument", "client_cert, client_key, token and server_cert are for url")
		}
		if where, err = socket(in.Socket); err != nil {
			return nil, err
		}
		if c, err = lxdclient.ConnectLXDUnixWithContext(ctx, where, &lxdclient.ConnectionArgs{UserAgent: "sidera-lxd", TransportWrapper: record}); err != nil {
			return nil, fmt.Errorf("lxd at %s: %w", where, err)
		}
	}
	if _, _, err := c.GetProject(in.Project); err != nil {
		c.Disconnect()
		return nil, fmt.Errorf("lxd at %s: project %s: %w", where, in.Project, err)
	}
	return &session{c: c.UseProject(in.Project), project: in.Project, owner: in.Owner, where: where}, nil
}

// remote connects over HTTPS, with a client certificate or a token, trusting the server certificate the course gave
// and nothing else: no system CA, no trust on first use.
func remote(ctx context.Context, in connectIn) (lxdclient.InstanceServer, error) {
	if !strings.HasPrefix(in.URL, "https://") {
		return nil, sdk.Errorf("invalid_argument", "url %q: want https://HOST:PORT", in.URL)
	}
	// a file ends with a new line, which a header refuses
	token := strings.TrimSpace(string(in.Token))
	switch {
	case len(in.ServerCert) == 0:
		return nil, sdk.Errorf("invalid_argument", "url needs server_cert")
	case token != "" && len(in.ClientCert)+len(in.ClientKey) > 0:
		return nil, sdk.Errorf("invalid_argument", "token, and client_cert with client_key: give one of them")
	case token == "" && (len(in.ClientCert) == 0 || len(in.ClientKey) == 0):
		return nil, sdk.Errorf("invalid_argument", "url needs client_cert and client_key, or token")
	case strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }):
		return nil, sdk.Errorf("invalid_argument", "token: it is not a token of LXD")
	}
	c, err := lxdclient.ConnectLXDWithContext(ctx, in.URL, &lxdclient.ConnectionArgs{
		TLSServerCert: string(in.ServerCert),
		TLSClientCert: string(in.ClientCert),
		TLSClientKey:  string(in.ClientKey),
		BearerToken:   token,
		UserAgent:     "sidera-lxd",

		TransportWrapper: record,
	})
	if err != nil {
		// the client's errors name the URL and the TLS failure, never the key
		return nil, fmt.Errorf("lxd at %s: %w", in.URL, err)
	}
	if token == "" {
		return c, nil
	}
	// an LXD that does not take the token answers as to a stranger, and what
	// follows would only say that there is no such project
	s, _, err := c.GetServer()
	if err != nil {
		c.Disconnect()
		return nil, fmt.Errorf("lxd at %s: %w", in.URL, err)
	}
	if s.Auth != "trusted" {
		c.Disconnect()
		return nil, sdk.Errorf("lxd", "lxd at %s does not accept the token: it has ended, another one took its place, or this LXD is older than 6", in.URL)
	}
	return c, nil
}

// recorder shows the requests of an operation, with their answers, on the page
// of the run. LXD's client wants to reach the transport below it.
type recorder struct {
	sdk.HTTPRecorder
	below *http.Transport
}

func (r recorder) Transport() *http.Transport { return r.below }

func record(t *http.Transport) lxdclient.HTTPTransporter {
	return recorder{sdk.HTTPRecorder{Next: t}, t}
}

// socket is the path given, or the first of sockets that exists.
func socket(path string) (string, error) {
	if path != "" {
		return path, nil
	}
	for _, s := range sockets {
		if _, err := os.Stat(s); err == nil {
			return s, nil
		}
	}
	return "", sdk.Errorf("endpoint_unreachable", "no LXD socket at %s: give socket, or url", strings.Join(sockets, " or "))
}

// client binds the session's client to the context of one operation: the
// client keeps the context it was made with, which ends with lxd.connect.
func (s *session) client(ctx context.Context) lxdclient.InstanceServer {
	if c, ok := s.c.(interface {
		WithContext(context.Context) lxdclient.InstanceServer
	}); ok {
		return c.WithContext(ctx)
	}
	return s.c
}

func disconnect(_ context.Context, s *session) error {
	s.c.Disconnect()
	return nil
}
