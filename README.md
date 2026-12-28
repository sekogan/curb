# curb

Sandbox runner for AI coding agents. Curb your AI's enthusiasm.

curb runs each tool in an isolated [Podman](https://podman.io/) container. The
container mounts your current project as the workspace. curb builds the
container image at the first start and reuses it later. It rebuilds the tool
layer when the tool has a new release. It rebuilds the images when a new curb
changes their Dockerfiles. Configuration and credentials are mounted from the
host. So they persist across starts.

The project directory is mounted at the same path as on the host, with symlinks
resolved. So Claude Code keeps sessions, memory and prompt history per project.
Container and host sessions of one project share them. curb refuses some
directories as the workspace:

- a directory that would hide paths the container needs, such as `/`
- your home directory and each directory that contains it
- `~/.config`, because the tool could then change your own curb configuration
- a directory that contains the approvals of curb
- a host system directory such as `/usr` and anything under it
- a directory with a colon in its physical path

`~/.config` or your own `curb.yaml` there may be a symlink. curb then also
refuses the directories on the way to its target. So curb cannot run in a
dotfiles repository that holds your `curb.yaml`. To run it there, replace the
symlink with a file.

This curb is the Go rewrite of the bash curb from the `main` branch. It installs
to the same path and replaces the bash curb. To go back, install the bash curb
from `main` again. The two curbs use different images, labels and locks. So
neither takes the images of the other.

## Installation

The build needs Go 1.26 or later:

```sh
make install
```

This builds a static `curb` binary and installs it to `~/.local/bin/curb`. Set
`BIN_DIR` to install it elsewhere. A plain `make` only builds `curb` in the
source directory.

The host needs `podman`. It also needs `catatonit`, the init process that podman
runs with `--init`. On Fedora and RHEL it is only a weak dependency of podman:

```sh
sudo dnf install catatonit
```

The host needs no `flock` and no `curl`.

Ctrl+Z stops the tool inside the container, and nothing resumes it. To resume
it, run this from another terminal:

```sh
podman kill --signal CONT <container>
```

`podman ps` shows the container name.

## Features

- **Isolation.** The tool runs in a container. It can access only the current
  directory and its config. It sees nothing else on the host.
- **Custom base images.** Build any tool on top of a Debian/Ubuntu or
  RHEL/Fedora/UBI image. Then the container has the exact toolchain your project
  needs.
- **Per-project configuration.** Commit a `curb.yaml` (written by `curb init`)
  or `.config/curb.yaml` to pin the base image for a project. If both exist,
  `curb.yaml` wins.
- **Local configuration.** Put your own settings for a project into
  `curb.local.yaml` next to its configuration file. Do not commit it.
- **Extra mounts.** Mount more host directories into the container. They are
  read-only by default. Use `-m/--mount` or the `mounts` list in `curb.yaml`. A
  mount goes to the host path of its source unless `SRC:DEST` names another
  path. A mount must not hide a system directory of the container or a path that
  curb mounts itself. It must not lie inside a path that curb mounts itself. Its
  source must not be a host system directory, contain one or lie inside one. The
  physical path of its source must not hold a colon. A read-write mount must not
  contain `~/.config` or your own `curb.yaml` there. It must not contain the
  approvals of curb. A directory inside `~/.config` is fine.
- **Approval of mounts and base images.** curb asks once before it uses a mount
  or a base image from a configuration file in the workspace.
- **SELinux-aware.** Volume mounts are labelled correctly for SELinux hosts
  (Fedora, RHEL).

> [!WARNING]
> All tools run in **no-confirmation mode**: `--dangerously-skip-permissions`
> for Claude and `--yolo` for Copilot. So they run commands without asking. The
> container limits what they can reach. But it does **not** make this fully
> safe. A prompt injection attack can still make the tool send the contents of
> your working directory elsewhere.
>
> The tool can also change the configuration files in the workspace and in its
> `.config` directory. These are `curb.yaml` and `curb.local.yaml`. So curb asks
> you before it uses a new mount or a new base image from them. Read each line
> before you type `y`. An approved mount gives the tool more of your host. A
> hostile base image can also affect your other workspaces. `git status` may not
> show such a change, because `curb.local.yaml` is usually ignored.
>
> It is risky to mount anything that belongs to the podman configuration or to
> podman images. Avoid it. Examples are `~/.config/containers`,
> `~/.local/share/containers` and the podman socket. A tool that can write them
> can change later podman starts. It can then reach the host. This also applies
> to a workspace in one of these places, or to one that holds their real files.
> curb does not check for this.

## Configuration

curb reads `~/.config/curb.yaml` first. Then it reads `curb.yaml` in the
workspace. If the workspace has no `curb.yaml`, curb reads `.config/curb.yaml`
there instead. Last it reads `curb.local.yaml` from the directory of the
workspace file. Each file is optional. curb ignores `curb.local.yaml` if the
workspace has no configuration file.

A later file takes precedence over an earlier one. The mounts of all files add
up. Options on the command line take precedence over all files. curb never reads
the `curb.conf` files of the bash curb. Convert a `curb.conf` to `curb.yaml` by
hand.

`curb init` writes a new `curb.yaml` with comments in the current directory. To
create the user file, run it in `~/.config`:

```sh
cd ~/.config && curb init
```

`curb.local.yaml` is for settings that you do not share with the project. Add it
to `.gitignore`.

A file is YAML. Lines that start with `#` are comments. An empty file is valid.
An unknown key is an error. The keys are:

| Key | Value |
|---|---|
| `base-image` | The base image to build each tool on. The default is `node:lts-slim`. |
| `auto-update` | `true` or `false`. It turns the update check at each start on or off. The default is `true`. |
| `mounts` | A list of mount specs `SRC[:DEST][:ro\|rw]`. A leading `~/` in `SRC` means your home. A relative `SRC` is relative to the workspace. |

An example file:

```yaml
base-image: fedora:41
auto-update: false
mounts:
  - ~/datasets
  - /srv/shared:/mnt/shared:rw
```

The `mounts` of the workspace file add to the `mounts` of the user file. The
`mounts` of `curb.local.yaml` add to both. They never replace them. No file can
remove a mount of an earlier file. curb refuses two mounts at one container path
if their sources or modes differ. The `-m` and `--mount` options add to the
final list.

### Approval of mounts and base images

The tool can write the workspace. So curb does not trust the mounts and the base
image of `curb.yaml` and `curb.local.yaml` there. It asks for your approval
before any image work.

These need no approval:

- mounts from `~/.config/curb.yaml` and `-m`
- a workspace mount that repeats one of them
- a base image from `~/.config/curb.yaml` or `-b`
- the default base image
- a workspace `base-image` that repeats the default or the value in
  `~/.config/curb.yaml`

curb lists the new base image and the new mounts of each file. Then it asks one
question for all of them. Type `y` or `yes` to approve them all. Any other
answer stops curb.

An approval of a mount covers one physical source path, container path and mode
in one workspace. curb asks again when one of them changes.

An approval of a base image covers its exact text in all your workspaces. curb
asks again when the text changes. It does not ask when the image behind the text
changes. So do not approve an image that a tool can write, such as an archive in
the workspace. With a relative path the approval also covers the file at that
path in your other workspaces. curb asks only about the base image that it is
about to use. With `-b` it does not ask about the one in the file.

Without a terminal curb cannot ask. It then lists what is new and fails. Start
curb once in a terminal to approve it. `--no-run` starts no container, so it
does not ask about mounts. It builds images, so it asks about a new base image.

The approvals are small text files in `~/.local/state/curb2/approvals`. If
`XDG_STATE_HOME` is set, they are in `$XDG_STATE_HOME/curb2/approvals`. To take
an approval back, delete its file. To take all back, delete the directory. This
finds the approvals for one path or base image:

```sh
grep -l datasets ~/.local/state/curb2/approvals/*
```

Deleting an approval does not remove the images. After a bad base image, stop
your containers and run `podman image prune --all`. It deletes all unused
images, also your own.

### Symlinks

A tool can replace a directory or a file in its workspace with a symlink. The
next start would then mount another host path. So curb follows a symlink in the
path of a mount only in places that no tool can write. The link must lie
directly in one of these directories:

- your home, such as `~/src` or `~/.gitconfig`
- a directory on the way to your home, such as `/` with a link from `/home` to
  `/var/home`
- `~/.config`

curb refuses every other link in the path of a mount. This also covers the git
files and the tool directories that curb mounts itself. The error names the link
and its target. If the target is right, use the physical path instead. curb
checks all paths again just before the container starts. `--no-run` follows the
same rule, because the later start would fail anyway.

The path of the workspace may go through symlinks in any place. curb refuses
only a link that lies inside the workspace it leads to. A tool that ran in a
parent directory could replace a project with a link to another host path. curb
does not detect this. So check your project directories after you run a tool in
a directory that contains them.

## Updating the image

At each start curb checks for a new release of the tool. If there is one, curb
rebuilds the tool layer first. You see the build output and wait. The image
turns off the tool's own updater. Its download would be lost when the container
exits. To turn the update off, set `auto-update: false` in `curb.yaml` or pass
`--no-auto-update`. Parallel starts build only once.

A new curb can bring changed Dockerfiles. curb compares them with the images at
each start. If they differ, curb rebuilds the images with the podman cache. This
check needs no network. It runs even when the update is off. The rebuild then
keeps the installed tool version. An image from an older curb without the needed
labels is rebuilt once.

All tools on one base image share a common image below the tool layer. When the
common image is rebuilt, each tool gets its rebuild at its own next start. This
also happens after `--rebuild=curb` or `--rebuild=base` with another tool.

The check can fail, for example without network. The update itself can fail too.
In both cases curb shows the error and waits for Enter. Then it starts the image
it has. Ctrl+C in that wait ends curb. curb does not wait under `--no-run` or
without a terminal. Ctrl+C during the update skips it.

A failed check does not stop the rebuild for a changed Dockerfile. curb then
prints a line and installs the installed tool version again. This is not a
failed update.

`--rebuild` rebuilds the image without cache. Its value says how deep the
rebuild goes:

| Level | Rebuilds | Downloads |
|---|---|---|
| `tool` (default) | the tool only | the tool |
| `curb` | everything curb adds to the base image: system packages, the user account and the tool | all system packages and the tool |
| `base` | the same as `curb`, after pulling the base image again | the same as `curb`, plus the base image if the registry has a newer one |

`base` fails for a base image that exists only locally.

`--no-run` builds the missing images. It rebuilds images with a changed
Dockerfile. It also updates the tool layer unless the update is off. With
`--rebuild` it rebuilds the image instead. Then it exits without starting the
tool. The exit code is not zero if the check or the update failed. It asks
before it uses a new base image from a workspace file. Without a terminal it
then fails. It does not ask about mounts. It ignores arguments after `--`. So a
script can add it to any command line it already uses.

To avoid the wait at the first start of the day, run `--no-run` from cron:

```sh
0 3 * * * ~/.local/bin/curb claude -C ~/projects/myapp --no-run
```

One line per tool and base image is enough.

cron has no terminal. So the job fails if the workspace sets a base image that
you have not approved. Start curb once in a terminal to approve it. If your
shell sets `XDG_STATE_HOME`, set it in the crontab too, with the full path.

After a build curb removes its old images that have no tag. An image in use by a
running container stays until a later build.

## Tools

### claude

Runs [Claude Code](https://claude.ai/code). Mounts `~/.claude` and
`~/.claude.json` from the host. So sessions and config persist.

```sh
curb claude                                 # launch in the current directory
curb claude -C ~/projects/myapp             # launch in a specific directory
curb claude -b ghcr.io/myorg/dev:latest     # use a custom base image
curb claude -m ~/datasets                   # mount read-only at its host path
curb claude -m /srv/cache:/cache:rw         # mount read-write at /cache
curb claude --no-auto-update                # start without the update check
curb claude --rebuild                       # reinstall claude without cache
curb claude --rebuild=base                  # rebuild the whole image
curb claude --no-run                        # update without starting claude
curb claude -- --model claude-opus-4-6      # pass arguments directly to claude
```

### copilot

Runs [GitHub Copilot CLI](https://github.com/github/copilot-cli). Mounts
`~/.copilot` from the host. So authentication and config persist.

```sh
curb copilot                                # launch in the current directory
curb copilot -C ~/projects/myapp            # launch in a specific directory
curb copilot -b ghcr.io/myorg/dev:latest    # use a custom base image
curb copilot --rebuild                      # reinstall copilot without cache
```

In the copilot image `~/.local/bin` is not on `PATH`. Call a program you install
there by its full path.

## License

This project is under the [MIT License](LICENSE).
