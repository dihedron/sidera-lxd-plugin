# sidereal-lxd-plugin

The LXD plugin of [sidereal](https://github.com/dihedron/sidereal): plays that manage projects, networks, storage pools and volumes, profiles, instances and snapshots, and run commands and copy files inside instances, through LXD's API, on the local Unix socket or on a remote server over HTTPS.

The design is in sidereal's repository: [sidereal-lxd-plugin.md](https://github.com/dihedron/sidereal/blob/main/.specs/sidereal-lxd-plugin.md).

## Status

Not released. The plugin connects to LXD, on its Unix socket or over HTTPS with a pinned server certificate, and reads objects: `lxd.connect`, `lxd.info` and `lxd.query` (step 1 of the plan). The operations that change LXD come with the next steps.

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
    # The local LXD, on its Unix socket (the snap's, or /var/lib/lxd/unix.socket).
    lx = lxd.connect(project = "lab")

    # A remote LXD over HTTPS: a trusted client certificate, and the server's
    # certificate, which is the only one accepted.
    far = lxd.connect(
        url = "https://lxd.example.org:8443",
        client_cert = secret("file:certs/client.crt"),
        client_key = secret("file:certs/client.key"),
        server_cert = secret("file:certs/server.crt"),
        project = "lab",
    )

    web = lxd.info(lx, kind = "instance", name = "web-01")
    if web.out.exists:
        log("web-01 is", json.decode(web.out.json)["status"])
    api = json.decode(lxd.query(far, path = "/1.0").out.json)
    return api["api_version"]
```

`lxd.info` reads a project, network, storage pool, storage volume (with `pool`), profile or instance; `lxd.query` reads any path of the API with GET, in the endpoint's project unless the path names one. An object that is not there gives `exists = False`, not an error. `sidereal operation show lxd.info` lists the arguments; the specification shows the operations still to come, with complete plays.

`make lab` runs the operations against the LXD of this machine, in a project of their own that it removes afterwards: on the Unix socket, and over HTTPS when LXD listens on it (`lxc config set core.https_address 127.0.0.1:8443`), with a client certificate trusted for that project only and removed at the end.

## Build

```bash
make          # lint, then build for the current platform into dist/
make test     # tests with coverage and the race detector
make help     # every target
```

[RELEASING.md](RELEASING.md) says how a release is made.

## License

AGPL-3.0-only; see [LICENSE](LICENSE). The plugin links LXD's Go client, which is under the same license. sidereal itself is MIT: it runs the plugin as a separate program.
