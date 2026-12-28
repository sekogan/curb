# curb architecture

curb starts an AI coding tool in a podman container. The tools are claude and
copilot. curb is written in Go. Its shape copies toolbx and the Go distrobox.

## Context

- A developer runs curb on a Linux host in a project directory. curb supports
  only Linux, because rootless podman runs only there.
- curb drives podman through its CLI. Podman builds the images, pulls base
  images and runs the container.
- curb asks each tool vendor over HTTPS for the latest tool version.
- curb reads a user configuration file, a workspace configuration file and a
  local configuration file. The local file holds the settings of one developer
  for the workspace.

## Packages

The command sits in `cmd/curb`. All other packages sit under `internal/`.

- `cmd/curb` is the entry point.
- `cli` is the composition root. It owns the command line, all user output and
  the exit codes.
- `config` owns the configuration files and their format.
- `mount` owns the mount specs and the rules for safe mounts.
- `approval` owns the stored approvals of the user and their format.
- `tool` owns the notion of a tool and the registry.
- `tool/claude` and `tool/copilot` each own the knowledge of one tool.
- `image` owns the images, their names, labels and locks. The common image is
  the lower layer. Each tool image sits on top of it.
- `imagebuilder` owns bringing the images of one start up to date.
- `bindings` owns what one tool run shares between the host and the container.
- `podman` owns the podman command lines.

## Imports

```
cmd/curb -> cli
cli -> config, mount, tool, tool/claude, tool/copilot, imagebuilder, bindings, podman, approval
approval -> mount
bindings -> mount, podman
tool/claude, tool/copilot -> tool
imagebuilder -> image
image -> podman
podman -> mount
config -> mount, go.yaml.in/yaml/v3
mount, tool -> standard library only
```

A test in `cli` fails on any import outside this table. `go.yaml.in/yaml/v3` is
the only third-party module allowed in the project. "Configuration format" below
gives the reason.

## Composition root

`cli` builds the tool registry. This one place knows which tools exist. Adding a
tool means one new package and its registration in `cli`.

Tool knowledge stays in the tool packages. A test fails when code outside the
tool packages names a tool.

## Process state

`cli` owns the process state: the environment, the working directory and the
standard streams. Other packages get it from `cli`.

All tests run in parallel. Go does not allow a parallel test to change the
environment or the working directory. So process state enters at one place, and
curb never changes its working directory.

## Run of curb

curb is one static Go binary with the Dockerfiles embedded. It needs no share
directory for its Dockerfiles. The host needs no `flock` and no `curl`.

curb runs no daemon and no other background process. Each run starts, does its
work and ends. The images must be current only at a start. So the start brings
them up to date.

curb ends by replacing itself with `podman run`. Podman then owns the terminal
and Ctrl+C. Its exit code becomes the exit code of curb.

curb assumes that the network works, because the tools need it to do any work.
It has no special handling for a missing network. Retries and timeouts are
allowed.

## Data and state

- Podman holds the only lasting state of the images. This state is the images
  and their labels.
- No file records the state of an image or the latest tool version. The user and
  other programs can remove an image at any time.
- A label marks every image that curb builds.
- Approvals are the one other lasting state of curb. They live in files of their
  own in the state directory of the user. Podman does not know them.
- A label on each tool image records its tool version. Updates are decided
  against it.
- Labels also record which Dockerfile an image comes from and which common image
  a tool image sits on. An image is stale when either has changed.
- A tool Dockerfile is a contract between `image` and its tool package.
- Tool data lives in the host home. So it survives between runs.
- The user configuration file belongs to the user.

## Image builds

The build flow of a start is apart from the images. The flow needs the version
check and the user output. `image` knows nothing about starts.

A new curb can bring new Dockerfiles. So a start rebuilds a stale image even
when the auto-update is off. The auto-update setting covers only the tool
version. With it off, the rebuild keeps the installed version.

A failed version check is a failed update like any other. The start goes on with
the existing image. The rebuild of a stale image goes on with the installed
version.

A start rebuilds at most the common image and the image of its own tool. When
the common image changes, the other tools follow at their next start.

A build is planned without locks. Under the locks the images are checked again.
So parallel starts build an image only once.

Each image has its own lock. All tools share the common image. So a claude
update and a copilot update run at the same time.

A start locks the lower layer first. One fixed order prevents two curb processes
from waiting for each other forever.

A start holds its locks until its tool build ends. So two tools that both need a
new common image build one after the other.

Locks are file locks. curb holds no lock when the container starts.

## Trust boundaries

The tool can write the workspace. So curb does not trust the files there. A tool
could otherwise give itself more access at the next start.

### Protected places

No container gets write access to these places:

- the user configuration file and its directory
- the approvals
- the home directory itself and each directory on the way to it

A container can still get write access to a directory inside the home.

### Approvals

A workspace configuration file can add mounts or change the base image. The
local configuration file can do the same. curb asks the user on the host before
it uses such a mount or base image. Values from the user configuration file and
the command line come from the user and need no approval. No option replaces the
question.

An approval of a mount covers the physical paths and not the content of the
file. It holds for one workspace.

All workspaces share the image storage of podman. A hostile base image can
replace or imitate images that other workspaces use. So an approval of a base
image holds for all workspaces. It comes before any podman command that can load
or build an image. This also applies to a run that only builds images.

### Symlinks

A tool can replace a path in its workspace with a symlink. The next start would
then mount what the tool chose. So curb follows a symlink in the path of a mount
only where no container can write. It refuses any other link there. This rule
depends on the protected places above.

This rule does not cover the path of the workspace. The user chooses that path
at each start. curb accepts one risk there. A tool that ran in a parent
directory can swap a project for a link.

## Configuration format

A configuration file is YAML. A new configuration file must hold comments, and
YAML has them. The standard library has no YAML parser. So `config` uses
`go.yaml.in/yaml/v3`. The module has no dependencies of its own.

## Testing

Tests need no podman and no network. Fakes stand in at those boundaries. Tests
use the real tool registry. So a bad tool spec fails in tests and not at a
user's start.
