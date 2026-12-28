# lxd.info

Reads an object of LXD: a project, a network, a storage pool or volume, a profile or an instance.

An object that is not there is an answer, and not a failure: exists is then False. For what has no kind here use lxd.query.

Fails:
  With invalid_argument for a storage_volume without pool. With lxd when LXD refuses to answer.

Example:
  web = lxd.info(lx, kind = "instance", name = "web-01")
  if web.out.exists:
      log.info(json.decode(web.out.json)["status"])

# lxd.query

Reads any path of LXD's API, with GET.

It reads in the project of the endpoint, unless the path names another. A path that is not there is an answer, and not a failure: exists is then False. LXD documents its API at https://documentation.ubuntu.com/lxd/latest/api/.

Fails:
  With invalid_argument when the path is not one of the API. With lxd when LXD refuses to answer.

Example:
  cores = json.decode(lxd.query(lx, path = "/1.0/resources").out.json)["cpu"]["total"]

# lxd.project

Keeps a project as the course says, or absent.

Only the config keys that the course gives are compared and set; with exact the others go. Its features are set when it is created and never changed. To use the project, connect again with project = NAME.

Fails:
  With precondition when the features are not those it was created with, or when the endpoint has an owner and the project lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses, such as to delete a project with something in it.

Example:
  lxd.project(lx, name = "lab", features = {"images": False})

# lxd.network

Keeps a network as the course says, or absent.

Only the config keys that the course gives are compared and set; with exact the others go. An address asked as auto is kept as LXD chose it. The type is set when it is created and never changed.

Fails:
  With precondition when it has another type, or when the endpoint has an owner and the network lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses, such as to delete a network in use.

Example:
  lxd.network(lx, name = "lab0", config = {"ipv4.address": "203.0.113.1/24", "ipv4.nat": "true"})

# lxd.storage_pool

Keeps a storage pool as the course says, or absent.

Only the config keys that the course gives are compared and set; with exact the others go. The driver and the source are set when it is created and never changed.

Fails:
  With invalid_argument when the pool is to be created and driver is missing. With precondition when it has another driver or source, or when the endpoint has an owner and the pool lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses, such as to delete a pool in use.

Example:
  lxd.storage_pool(lx, name = "lab", driver = "dir")

# lxd.storage_volume

Keeps a custom storage volume as the course says, or absent.

An absent volume is deleted with what it holds. Only the config keys that the course gives are compared and set; with exact the others go. The content type is set when it is created and never changed.

Fails:
  With precondition when it has another content type, or when the endpoint has an owner and the volume lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses, such as to delete a volume in use or to shrink one.

Example:
  lxd.storage_volume(lx, pool = "lab", name = "cache", size = "10GiB")

# lxd.profile

Keeps a profile as the course says, or absent.

Only the config keys and the devices that the course gives are compared and set, each device whole; with exact the others go. LXD applies a change to the instances that use the profile.

Fails:
  With precondition when the endpoint has an owner and the profile lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses, such as to delete a profile in use.

Example:
  lxd.profile(lx, name = "small", config = {"limits.cpu": "2"}, devices = {"root": {"type": "disk", "path": "/", "pool": "lab"}})

# lxd.instance

Keeps a container or a virtual machine as the course says: running, stopped, off or absent.

It creates an instance that is missing, from image, and starts it. On one that is there, only the config keys, the devices and the profiles that the course gives are compared and set; with exact the other keys and devices go. An absent instance has its power cut, and is deleted with its snapshots and all it holds.

stopped asks the system of the instance to shut down, and fails when it is not down after a minute. off cuts the power, and what was only in memory is lost, as when a host fails. An instance that is down is both.

The addresses come from the instance, which may have none yet right after a start. In a simulation, those of an instance that would change are Unknown.

Fails:
  With invalid_argument when it is to be created and image is missing. With precondition when it has another type, or another image if image is a fingerprint, or when the endpoint has an owner and the instance lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With timeout when wait_agent waits longer than the deadline of the call. With lxd when the instance does not shut down in a minute, or when LXD refuses, such as for an image that is not there.

Example:
  web = lxd.instance(lx, name = "web-01", type = "virtual-machine", image = "ubuntu:24.04", profiles = ["small"], wait_agent = True)
  lxd.instance(lx, name = "web-01", type = "virtual-machine", state = "stopped")

# lxd.snapshot

Keeps a snapshot of an instance, or absent.

A snapshot that is there is left as it is, however old: a second run does not take it again. To take a new one, use another name or make it absent first.

Fails:
  With not_found when there is no such instance. With precondition when the endpoint has an owner and the instance lacks its key. With lxd when LXD refuses, such as a stateful snapshot of an instance that does not allow it.

Example:
  lxd.snapshot(lx, instance = "web-01", name = "clean")

# lxd.restore

Returns an instance to a snapshot.

What the instance wrote since then is lost. It always counts as a change, and does not run in a simulation.

Fails:
  With not_found when there is no such instance or snapshot. With precondition when the endpoint has an owner and the instance lacks its key. With lxd when LXD refuses.

Example:
  lxd.restore(lx, instance = "web-01", snapshot = "clean")

# lxd.exec

Runs a command in an instance, through LXD and not over SSH.

The command gets its arguments as they are, without a shell unless argv names one. An exit status other than 0 is an answer, and not a failure: look at rc. A secret goes in secret_env, not in argv or env, which the logbook keeps.

It always counts as a change, and does not run in a simulation; where a question is enough use lxd.exec_query.

Fails:
  With invalid_argument when argv is empty. With not_found when there is no such instance. With precondition when the endpoint has an owner and the instance lacks its key. With lxd when LXD cannot run it, such as in an instance that is stopped.

Example:
  r = lxd.exec(lx, instance = "web-01", argv = ["apk", "add", "curl"])
  assert_(r.out.rc == 0, r.out.stderr)

# lxd.exec_query

Runs a command that only looks in an instance, through LXD and not over SSH.

It is like lxd.exec, but never counts as a change and runs in a simulation too, so that what comes after it can decide on real answers. That the command changes nothing is the word of its author: sidera does not check it.

Fails:
  With invalid_argument when argv is empty. With not_found when there is no such instance. With precondition when the endpoint has an owner and the instance lacks its key. With lxd when LXD cannot run it, such as in an instance that is stopped.

Example:
  lxd.exec_query(lx, instance = "web-01", argv = ["cloud-init", "status", "--wait"], _timeout = "10m")

# lxd.file_put

Writes a file in an instance, if its content, mode or owner differ.

The directory of the file must be there. A virtual machine needs lxd-agent, which wait_agent of lxd.instance waits for.

Fails:
  With invalid_argument unless exactly one of data and secret_data is given, or for a path that is not absolute or a mode that is not octal. With not_found when there is no such instance. With precondition when path is not a file, or when the endpoint has an owner and the instance lacks its key. With lxd when LXD cannot write it.

Example:
  lxd.file_put(lx, instance = "web-01", path = "/etc/motd", data = "managed\n", mode = "0644")

# lxd.file_get

Reads a file of an instance, such as a host key.

A virtual machine needs lxd-agent, which wait_agent of lxd.instance waits for. The content is not masked in the logbook, so this is not the way to read a secret.

Fails:
  With not_found when there is no such file or instance. With precondition when path is not a file, or the file is longer than max_bytes. With invalid_argument for a path that is not absolute. With lxd when LXD cannot read it.

Example:
  key = lxd.file_get(lx, instance = "web-01", path = "/etc/ssh/ssh_host_ed25519_key.pub").out.content

# lxd.object

Keeps any object of LXD's API as the course says, or absent.

It serves the objects that have no operation of their own and that are created with POST, changed with PUT and deleted with DELETE, such as a network ACL. Only the fields of body are compared, and lists in any order. LXD checks the fields, and sidera does not: a misspelt one may be ignored.

Fails:
  With invalid_argument when path is outside the API, or body or create_body is not a JSON object. With precondition when the endpoint has an owner and the object lacks its key. With concurrent_modification when somebody else changed it meanwhile: run the course again. With lxd when LXD refuses.

Example:
  lxd.object(lx, path = "network-acls", name = "web", body = json.encode({"egress": [{"action": "allow", "state": "enabled"}]}))
