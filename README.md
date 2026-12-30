<p align="center"><img src="assets/logo/sidera.svg" width="96" height="96" alt="sidera: a white four-pointed star with an S cut out of it, in a starry sky"></p>

# sidera-lxd-plugin

The LXD plugin of [sidera](https://github.com/dihedron/sidera): courses that manage projects, networks, storage pools and volumes, profiles, instances and snapshots, and run commands and copy files inside instances, through LXD's API, on the local Unix socket or on a remote server over HTTPS.

The design is in sidera's repository: [sidera-lxd-plugin.md](https://github.com/dihedron/sidera/blob/main/.specs/sidera-lxd-plugin.md).

## Status

Version 0.11.0, a preview, for trying the plugin out and commenting on it. Until 1.0.0, its operations and their arguments may change between releases. It needs sidera 0.17.0 or later, and its packages for Linux 0.23.0.

New in 0.11.0:

- **What was asked of LXD**: with sidera 0.26.0 or later, the page of a run shows every request of an operation as a `curl` command, with its answer, and the secrets masked. An older sidera works as before, without them.
- **An icon and the details of the version** in the Windows binary.

Before upgrading:

- The operations have not changed. Install the plugin in each project: `sidera plugin install lxd@0.11.0 FILE`, or without the version and the file from a package.
- The run keeps the requests and the answers with its events: whoever may see a run can read them.

New in 0.10.0:

- **Packages for Linux**: `.deb`, `.rpm` and `.apk`, for amd64 and arm64. They put the plugin where `sidera plugin install lxd` finds it, without a version or a file. A package alone, or its upgrade, changes no project: each one pins the plugin in its `sidera.lock`, as before.

Before upgrading:

- The operations have not changed. The archive installs as before: `sidera plugin install lxd@0.10.0 FILE`.
- The packages need sidera 0.23.0 or later, installed from its own package.

New in 0.9.0:

- **Sign in to a remote LXD 6 with a bearer token**: `lxd.connect`, and a fleet from LXD, take `token` instead of `client_cert` and `client_key`. LXD 6 issues one for an identity of its own, which can have fewer rights than an administrator, and an end. LXD 5.21 knows no such tokens, and the error says so. `server_cert` stays required.
- **A test that the connection to LXD has a post-quantum key exchange** where LXD offers one.

Before upgrading:

- Install this plugin: `sidera plugin install lxd@0.9.0 FILE`. It needs sidera 0.17.0 or later, as 0.8.0 did.
- Nothing to change in courses, unless the range that `REQUIRES` gives for the plugin excludes 0.9.0. A course that uses `token` asks for `"[0.9.0,)"`.

New in 0.8.0:

- **A shutdown and a cut of the power are two states**: `lxd.instance` with `state = "stopped"` asks the system of the instance to shut down, as it did, and fails if it is not down after a minute. The new `state = "off"` cuts the power, as when a host fails, and what was only in memory is lost. An instance that is down is both.

Before upgrading:

- Install this plugin: `sidera plugin install lxd@0.8.0 FILE`. It needs sidera 0.17.0 or later, as 0.7.0 did.
- Nothing to change in courses, unless the range that `REQUIRES` gives for the plugin excludes 0.8.0. A course that uses `off` asks for `"[0.8.0,)"`.

New in 0.7.0:

- **Every operation says what it does to LXD**: `info`, `query`, `file_get` and `exec_query` read, `exec` and `restore` act, and the others ensure a state. `sidera course show` and `course preflight` (sidera 0.17.0) say from it what a course can do. That `exec_query` only reads is the word of whoever wrote its command.
- **Every operation is documented in full**: what it does, when it fails, and an example, in `sidera operation show` and in the manual.

Before upgrading:

- Install sidera 0.17.0, then this plugin: `sidera plugin install lxd@0.7.0 FILE`.
- Nothing to change in courses, unless the range that `REQUIRES` gives for the plugin excludes 0.7.0.

New in 0.6.0:

- **The range of sidera versions is an interval**, `[0.13.0,)`, as sidera 0.13.0 reads them. The plugin does what it did in 0.5.0.

Before upgrading:

- Install sidera 0.13.0, then this plugin: `sidera plugin install lxd@0.6.0 FILE`.
- Write the ranges of your courses again: `REQUIRES = requires(sidera = "[0.13.0,)", plugins = {"lxd": "[0.6.0,)"})`.

New in 0.5.0:

- **The plugin says which versions of sidera it works with**: sidera 0.12.0 compares it before it installs or starts a plugin, and refuses one that does not say it, such as the earlier versions of this one.

Before upgrading:

- Install sidera 0.12.0, then this plugin: `sidera plugin install lxd@0.5.0 FILE`.
- A course that loads `@op//lxd` says which versions of the plugin it works with, in `REQUIRES`.

New in 0.4.2:

- **`wait_agent` starts again an instance that stopped**: a virtual machine that reboots in its first boot can stay stopped, when LXD fails to bring it back. Before, the operation waited until its deadline. Now an instance that stays stopped for about 30 seconds is started again, once, and the operation reports the change. If it stops again, the operation fails with `lxd`.

New in 0.4.1:

- **The sidera-lxd-plugin Manual**, attached to the release as a PDF: setup, operation (every operation, the fleet source, remote LXD) and architecture and design, with the reference of every operation and setting, generated from the plugin's manifest. Its sources are in `docs/`, and `make docs` builds it.
- **A description for every argument and output**: `sidera operation show` named 36 fields without one, such as `exists`, `stdout` and the `instance` of the operations inside instances.

New in 0.4.0:

- **An instance with no address is an unreachable host**: the fleet source lists it, marked with the reason. sidera never dials it, and each operation on it fails as unreachable, naming it. The other hosts run, and so does the course that removes the instance. Before, one such instance failed the whole fleet.

Before upgrading:

- Install sidera 0.7.0: older versions ignore the mark, and then try the instance's name as its address.

New in 0.3.1:

- **Reads of files tried again**: under load, LXD now and then drops the connection of a file read (`connection reset by peer`). A read that fails for any reason but a missing file is tried up to three times. Before, one such drop in the host keys of one instance failed the whole fleet source.

New in 0.3.0:

- **Check mode**: the `json` of every object, and the `ipv4` and `addresses` of an instance, are known only after apply (`known_after_apply`). In `sidera course simulate` (sidera 0.5.0), a call that would change one returns them as Unknown, so the calls that depend on a machine not made yet are reported, not sent.

Before upgrading:

- Nothing to change for `course apply`. In a course you simulate, test `is_known(vm.out.json)` before asking an instance that may not exist yet.

New in 0.2.0:

- **sidera**: the engine, until now sidereal, is [sidera](https://github.com/dihedron/sidera); the plugin is **sidera-lxd-plugin**, its binary `sidera-lxd`, its module `github.com/dihedron/sidera-lxd-plugin`, built on sidera 0.4.0.
- **Fleet source**: a project that does not exist yet gives an empty fleet, so that the course that makes it can run.

Before upgrading:

- Install sidera 0.4.0: this plugin does not load in sidereal, and sidera does not load the plugin's earlier releases. Install it with `sidera plugin install lxd@0.2.0 ./sidera-lxd`.
- Rename the instance settings the fleet source reads: `user.sidereal.*` is now `user.sidera.*` (`address`, `port`, `user`, `become`, `groups`, `var.*`).

New in 0.1.5:

- **`lxd.exec` and `lxd.exec_query` give the statuses 127 and 126**: LXD fails the operation of a command that exits so, as if it were not found or not executable; the plugin reads the status from the failed operation, so that a script ending with 127, such as `command -v` in dash, is a status and not an error.

New in 0.1.4:

- **`lxd.object` changes with PUT**: the object as LXD has it, with the fields of `body` put in. LXD's PATCH of a group adds permissions instead of setting them (and 5.21 drops those it already has), so a group's permissions are now kept as given.
- **Lists compared in any order**: LXD sorts some, such as a group's permissions; a course that gives them in another order no longer sees a change on each run.

New in 0.1.3:

- **`create_body` on `lxd.object`**: fields sent only when the object is created, never compared or changed, for what LXD takes at creation and gives back under another name or not at all, such as an identity's certificate. A course can keep the inner LXD's TLS identities and their groups.

New in 0.1.2:

- **`lxd.exec_query`**: a command that only looks, such as `cloud-init status --wait`, never counts as a change, so that a second run of a course reports none.
- **Addresses asked as `auto`**: kept as the address LXD chose. Before, each run set `auto` again, and LXD chose a new one (an IPv6 prefix of a network, for example).

New in 0.1.1:

- **Instances**: a start or a stop that something else made first, such as `boot.autostart` when the host of the instances boots, is no longer a failure.

New in 0.1.0:

- **Fleet source**: `fleet: [plugin:lxd]` lists the instances of a project as hosts, with their groups, variables and `user.sidera.*` settings, and their host keys read through LXD, so that SSH checks them strictly with no `known_hosts`.
- **The words of sidera 0.1.0**: descriptions and errors say course, not play.

Before upgrading:

- Upgrade sidera to 0.2.0 or later: the host keys of the fleet source need it.

New in 0.0.1:

- **Endpoints**: `lxd.connect` on the Unix socket, or over HTTPS with a client certificate and a pinned server certificate; a project and an `owner` key for each.
- **Objects**: projects, networks, storage pools and volumes, profiles and instances kept as a course says, with diffs, `exact`, ETags, and `owner` guarding what the course did not make; `lxd.object` for the rest of the API.
- **Instances**: containers and virtual machines, running, stopped, off or absent, `wait_agent`, and their `ipv4` and `addresses`.
- **Inside instances**, through LXD and not SSH: `lxd.exec` and `lxd.exec_query`, `lxd.file_put` and `lxd.file_get`, snapshots and `lxd.restore`; secrets never appear in results or events.
- **Reading**: `lxd.info` and `lxd.query`.
- **Signed releases**: archives for Linux, macOS and Windows.

Known limits:

- On an instance that exists, `image` is compared only when it is a fingerprint, not an alias.
- The fleet source counts any error reading `/etc/ssh` of a virtual machine as an agent that does not answer: the host is then checked against `known_hosts`.
- A `PATCH` of a group in LXD 5.21 drops the permissions it already has instead of keeping them; `lxd.object` uses PUT. The bug is in LXD, not reported yet.
- Six advisories of the LXD daemon are listed in `.govulncheck-ignore`: they are in code of LXD's module that the plugin does not run.

## Install

Download the package or the archive for your platform from the [releases](https://github.com/dihedron/sidera-lxd-plugin/releases), with `checksums.txt` and `checksums.txt.asc`, then:

```bash
curl -fsSLO https://raw.githubusercontent.com/dihedron/sidera-lxd-plugin/main/packaging/signing-key.asc
gpg --import signing-key.asc
gpg --verify checksums.txt.asc checksums.txt      # "Good signature from sidereal-lxd-plugin packaging" (the key's first name)
sha256sum --check --ignore-missing checksums.txt  # "OK" for your file
```

On Linux, with sidera 0.23.0 or later from its own package:

```bash
sudo apt install ./sidera-lxd-plugin_VERSION_linux_amd64.deb            # Debian and Ubuntu
sudo dnf install ./sidera-lxd-plugin_VERSION_linux_amd64.rpm            # RHEL, AlmaLinux, Rocky, Fedora
sudo apk add --allow-untrusted ./sidera-lxd-plugin_VERSION_linux_amd64.apk   # Alpine
sidera plugin install lxd                      # in the project: copies it and pins it in sidera.lock
```

Anywhere else, from the archive:

```bash
tar xzf sidera-lxd-plugin_0.0.1_Linux_x86_64.tar.gz sidera-lxd
sidera plugin install lxd@0.0.1 ./sidera-lxd   # in the project: copies it and pins it in sidera.lock
```

From source, `make` builds it into `dist/` (see Build).

## Use

```python
load("@op//lxd", "lxd")

REQUIRES = requires(sidera = "[0.17.0,)", plugins = {"lxd": "[0.8.0,)"})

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

An LXD 6 or later also takes a bearer token, `token = secret("env:LXD_TOKEN")`, in place of `client_cert` and `client_key`.

Projects, networks, storage pools, storage volumes and profiles each have an operation that ensures it, with `state = "present"` (the default) or `"absent"`:

```python
    lx = lxd.connect(project = "lab", owner = "user.sidera-lab")
    lxd.storage_pool(lx, name = "lab", driver = "dir")
    lxd.storage_volume(lx, pool = "lab", name = "cache", size = "10GiB")
    lxd.profile(lx, name = "small",
                config = {"limits.cpu": "2", "limits.memory": "2GiB"},
                devices = {"root": {"type": "disk", "path": "/", "pool": "lab"}})
    lxd.project(lx, name = "scratch", features = {"images": False}, state = "absent")
```

Instances, containers or virtual machines, are `running` (the default), `stopped` (shut down), `off` (with the power cut) or `absent`:

```python
    lxd.instance(lx, name = "web-01", type = "virtual-machine", image = "images:debian/12/cloud",
                 profiles = ["small"], config = {"security.secureboot": "false"}, wait_agent = True)
    lxd.instance(lx, name = "old", state = "absent")    # the power is cut first
```

- `image` is needed to create the instance. It is an alias or a fingerprint, on the endpoint's LXD, on `server` (with `protocol`), or after `images:`, `ubuntu:` or `ubuntu-daily:`.
- On an instance that exists, `image` is compared only when it is a fingerprint.
- `wait_agent = True` waits until the instance answers. For a virtual machine, that means until `lxd-agent` is up. An instance that stops meanwhile, and stays so for about 30 seconds, is started again, once.
- `devices` are the instance's own, not those of its profiles.
- A running instance returns `ipv4`, its first global IPv4 address, and `addresses`, its global addresses by interface as the instance names them (a virtual machine says `enp5s0`, not `eth0`). Both are empty until the instance has an address: a fixed `ipv4.address` on its `nic` device avoids the wait. In `sidera course simulate`, a call that would change an instance or another object returns its `json`, `ipv4` and `addresses` as Unknown (`known_after_apply`): test them with `is_known()` before asking the instance anything.

- `config` and `devices` are compared key by key. The course's keys are set, and the others stay as they are, unless `exact = True`.
- What only the creation sets (a network's `type`, a pool's `driver` and `source`, a volume's `content_type`, a project's `features`) is never changed in place. A different value fails with `precondition`.
- With `owner`, every object the plugin creates gets that config key set to `yes`. An object without it is read, but never changed or deleted.
- Every change carries the ETag of what was read. If someone else changed the object in the meantime, the operation fails with `concurrent_modification`.
- Check mode shows the difference as a diff.

Inside instances, through LXD rather than SSH (for a virtual machine, `lxd-agent` must be up: `wait_agent = True`):

```python
    lxd.snapshot(lx, instance = "web-01", name = "clean")
    lxd.file_put(lx, instance = "web-01", path = "/etc/motd", data = "managed\n", mode = "0644")
    lxd.file_put(lx, instance = "web-01", path = "/root/token", secret_data = secret("env:TOKEN"), mode = "0600")
    r = lxd.exec(lx, instance = "web-01", argv = ["sh", "-c", "apk add curl"], secret_env = {"T": secret("env:TOKEN")})
    key = lxd.file_get(lx, instance = "web-01", path = "/etc/ssh/ssh_host_ed25519_key.pub").out.content
    lxd.restore(lx, instance = "web-01", snapshot = "clean")
```

- `lxd.exec` runs without a terminal and gives `rc`, `stdout` and `stderr`, each kept up to `max_output` bytes. A non-zero `rc` is not an error. Use `secret_env` for secrets: the engine redacts them in events and results.
- `lxd.file_put` writes only when the content, mode or owner differ. With `secret_data`, no diff shows the content.
- `lxd.file_get` fails on a file longer than `max_bytes`.
- `lxd.restore` and `lxd.exec` always count as changes; `lxd.exec_query`, for a command that only looks (such as `cloud-init status --wait`), never does.
- A config key ending in `.address` asked as `auto`, such as a network's `ipv6.address`, is kept as the address LXD chose for it: setting `auto` again would make LXD choose another.

`lxd.object` keeps any other object of the API that is created with POST, changed with PUT and deleted with DELETE, such as network ACLs, forwards, zones or auth groups. Only the fields of `body` (JSON) are compared, lists in any order; a change sends the object as LXD has it, with the fields of `body` put in:

```python
    lxd.object(lx, path = "network-acls", name = "web",
               body = json.encode({"egress": [{"action": "allow", "state": "enabled"}]}))
```

What an object takes only when it is made, and gives back under another name or not at all, goes in `create_body`: it is sent with the creation, and never compared or changed. An identity of the server, which LXD takes as `certificate` and gives back as `tls_certificate`:

```python
    lxd.object(lx, path = "auth/identities/tls", name = "spire",
               body = json.encode({"groups": ["spire"]}),
               create_body = json.encode({"certificate": pem}))
```

`lxd.info` reads a project, network, storage pool, storage volume (with `pool`), profile or instance; `lxd.query` reads any path of the API with GET, in the endpoint's project unless the path names one. An object that is not there gives `exists = False`, not an error. `sidera operation show lxd.info` lists the arguments; the specification has complete courses.

### Fleet source

The plugin also lists the instances of a project as hosts of sidera's fleet. It needs sidera 0.2.0 or later, for the host keys. A project that does not exist yet gives an empty fleet, so that the course that makes it can run; a host the course names is then unknown, as in any empty fleet. In `sidera.yaml`:

```yaml
fleet: [plugin:lxd]
sources:
  lxd:
    project: sidera-lab
    select: user.sidera-lab   # only the instances where this key is "yes"
    user: deploy
    become: sudo
```

`sidera fleet show` then lists them. The settings take `socket`, `url`, `client_cert`, `client_key`, `token` and `server_cert` as `lxd.connect` does, `status` (default `[Running]`), and `host_keys` (default `true`). Each instance becomes a host:

- **Address:** its first global IPv4 address, or `user.sidera.address`. A listed instance with neither, such as one still starting, is a host that sidera lists but never dials (sidera 0.7.0): each operation on it fails as unreachable, naming it, and the other hosts run.
- **Login:** `user.sidera.port`, `user.sidera.user` and `user.sidera.become` override the settings.
- **Groups:** those in `user.sidera.groups` (comma-separated), then its profiles, then `container` or `virtual-machine`. A group of the same name in `fleet.star` fails the fleet build.
- **Variables:** `user.sidera.var.NAME` gives `NAME`; the plugin adds `lxd_project`, `lxd_type`, `lxd_architecture`, `lxd_os` and `lxd_release`.
- **Host keys:** `/etc/ssh/ssh_host_*_key.pub` of a running instance, read through LXD (through the agent in a virtual machine), DSA keys left out. SSH then accepts only those keys, with no `known_hosts` and no trust on first use. An instance without them, or a VM without an agent, is checked against `known_hosts`.

The `user.sidera.*` keys are instance config, which anyone with access to LXD can read and change: put no secret in them.

`make lab` runs the operations against the LXD of this machine, in a project of their own, `sidera-plugin-test`, with a storage pool of that name, a bridge `sptest0` without addresses, an Alpine container (downloaded) and an Alpine virtual machine (when the machine has the image), and for the fleet source an Alpine container with `sshd` on a NAT bridge `sptest-net` (`10.245.0.0/24`), all removed afterwards: on the Unix socket, and over HTTPS when LXD listens on it (`lxc config set core.https_address 127.0.0.1:8443`), with a client certificate trusted for that project only and removed at the end.

## Build

```bash
make          # lint, then build for the current platform into dist/
make test     # tests with coverage and the race detector
make help     # every target
```

Building needs Go (the version in `go.mod`), [GoReleaser](https://goreleaser.com) v2 and golangci-lint v2.14.

[RELEASING.md](RELEASING.md) says how a release is made.

## License

AGPL-3.0-only; see [LICENSE](LICENSE). The plugin links LXD's Go client, which is under the same license. sidera is under the same license, and runs the plugin as a separate program.
