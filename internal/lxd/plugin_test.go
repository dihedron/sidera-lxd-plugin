package lxd

import (
	"testing"

	"github.com/dihedron/sidereal-lxd-plugin/pkg/metadata"
)

func TestPlugin(t *testing.T) {
	was := [3]string{metadata.VersionMajor, metadata.VersionMinor, metadata.VersionPatch}
	t.Cleanup(func() { metadata.VersionMajor, metadata.VersionMinor, metadata.VersionPatch = was[0], was[1], was[2] })
	metadata.VersionMajor, metadata.VersionMinor, metadata.VersionPatch = "1", "2", "3"
	if p := Plugin(); p.Name != "lxd" || p.Version != "1.2.3" || p.Doc == "" {
		t.Errorf("%+v", p)
	}
}
