# sidereal-lxd-plugin

The LXD plugin of [sidereal](https://github.com/dihedron/sidereal): plays that manage projects, networks, storage pools and volumes, profiles, instances and snapshots, and run commands and copy files inside instances, through LXD's API, on the local Unix socket or on a remote server over HTTPS.

The design is in sidereal's repository: [sidereal-lxd-plugin.md](https://github.com/dihedron/sidereal/blob/main/.specs/sidereal-lxd-plugin.md).

## Status

Not released; there are no operations yet. The plugin loads in sidereal, and the plan of the specification adds the operations step by step.

## Install

```bash
make                                          # lint, then build for this platform into dist/
sidereal plugin install lxd@0.0.0 dist/sidereal-lxd_linux_amd64_v1/sidereal-lxd
```

Building needs Go (the version in `go.mod`), [GoReleaser](https://goreleaser.com) v2 and golangci-lint v2.14.

## Use

```python
load("@op//lxd", "lxd")

def main(ctx):
    lx = lxd.connect(project = "lab", owner = "user.managed-by-sidereal")
    lxd.instance(lx, name = "web-01", image = "images:debian/12/cloud", state = "running")
```

The operations come with the steps of the plan; the specification shows all of them, with complete plays.

## Build

```bash
make          # lint, then build for the current platform into dist/
make test     # tests with coverage and the race detector
make help     # every target
```

[RELEASING.md](RELEASING.md) says how a release is made.

## License

AGPL-3.0-only; see [LICENSE](LICENSE). The plugin links LXD's Go client, which is under the same license. sidereal itself is MIT: it runs the plugin as a separate program.
