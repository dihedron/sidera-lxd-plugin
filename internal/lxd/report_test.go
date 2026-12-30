package lxd

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dihedron/sidera/pkg/sdk/sdktest"
)

// The page of a run shows each request of an operation, those for files too,
// which LXD's client sends in its own way, and no content of a file.
func TestRequestsShown(t *testing.T) {
	t.Setenv("LXD_PLUGIN_TEST_TOKEN", "s3cret")
	lx := fmt.Sprintf("lxd.connect(socket = %q, project = \"lab\", owner = \"user.owner\")", insideFake().unix(t))
	for call, want := range map[string][]string{
		`lxd.file_put(%s, instance = "c", path = "/root/token", secret_data = secret("env:LXD_PLUGIN_TEST_TOKEN"))`: {
			`"title":"GET /1.0/instances/c/files?path=/root/token"`, `"title":"POST /1.0/instances/c/files?path=/root/token"`, "6 bytes, mode 0644, owner 0:0"},
		`lxd.exec(%s, instance = "c", argv = ["echo", "hi"], secret_env = {"TOKEN": secret("env:LXD_PLUGIN_TEST_TOKEN")})`: {
			"/1.0/instances/c/exec", `echo\", \"hi`, `TOKEN\": \"***`, `"status":202`},
	} {
		got := sdktest.Requests(t, Plugin(), sdktest.Shell{}, fmt.Sprintf(call, lx))
		for _, w := range want {
			if !slices.ContainsFunc(got, func(r string) bool { return strings.Contains(r, w) }) {
				t.Errorf("no %s in\n%s", w, strings.Join(got, "\n"))
			}
		}
	}
}
