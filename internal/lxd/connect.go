package lxd

import (
	"context"
	"fmt"
	"os"
	"strings"

	lxdclient "github.com/canonical/lxd/client"
	"github.com/dihedron/sidereal/pkg/sdk"
)

// sockets are where LXD listens when the course names no socket: the snap's,
// then a package's. The plugin starts with an empty environment, so LXD_DIR
// and LXD_SOCKET are not read.
var sockets = []string{"/var/snap/lxd/common/lxd/unix.socket", "/var/lib/lxd/unix.socket"}

type connectIn struct {
	Socket     string     `sidereal:"socket" doc:"the Unix socket of a local LXD; default: the snap's, then /var/lib/lxd/unix.socket"`
	URL        string     `sidereal:"url" doc:"https://HOST:PORT of a remote LXD, instead of the socket"`
	ClientCert sdk.Secret `sidereal:"client_cert" doc:"PEM certificate the remote LXD trusts, such as secret(\"file:certs/client.crt\")"`
	ClientKey  sdk.Secret `sidereal:"client_key" doc:"its PEM private key"`
	ServerCert sdk.Secret `sidereal:"server_cert" doc:"PEM certificate of the remote LXD: the only one accepted"`
	Project    string     `sidereal:"project,default=default" doc:"the project of every operation"`
	Owner      string     `sidereal:"owner" doc:"a config key, such as user.managed-by-sidereal: set on what the plugin creates; what lacks it is never changed or deleted"`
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
		if len(in.ClientCert)+len(in.ClientKey)+len(in.ServerCert) > 0 {
			return nil, sdk.Errorf("invalid_argument", "client_cert, client_key and server_cert are for url")
		}
		if where, err = socket(in.Socket); err != nil {
			return nil, err
		}
		if c, err = lxdclient.ConnectLXDUnixWithContext(ctx, where, &lxdclient.ConnectionArgs{UserAgent: "sidereal-lxd"}); err != nil {
			return nil, fmt.Errorf("lxd at %s: %w", where, err)
		}
	}
	if _, _, err := c.GetProject(in.Project); err != nil {
		c.Disconnect()
		return nil, fmt.Errorf("lxd at %s: project %s: %w", where, in.Project, err)
	}
	return &session{c: c.UseProject(in.Project), project: in.Project, owner: in.Owner, where: where}, nil
}

// remote connects over HTTPS, trusting the server certificate the course gave
// and nothing else: no system CA, no trust on first use.
func remote(ctx context.Context, in connectIn) (lxdclient.InstanceServer, error) {
	if !strings.HasPrefix(in.URL, "https://") {
		return nil, sdk.Errorf("invalid_argument", "url %q: want https://HOST:PORT", in.URL)
	}
	if len(in.ClientCert) == 0 || len(in.ClientKey) == 0 || len(in.ServerCert) == 0 {
		return nil, sdk.Errorf("invalid_argument", "url needs client_cert, client_key and server_cert")
	}
	c, err := lxdclient.ConnectLXDWithContext(ctx, in.URL, &lxdclient.ConnectionArgs{
		TLSServerCert: string(in.ServerCert),
		TLSClientCert: string(in.ClientCert),
		TLSClientKey:  string(in.ClientKey),
		UserAgent:     "sidereal-lxd",
	})
	if err != nil {
		// the client's errors name the URL and the TLS failure, never the key
		return nil, fmt.Errorf("lxd at %s: %w", in.URL, err)
	}
	return c, nil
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
