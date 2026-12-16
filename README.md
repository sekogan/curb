# curb

Sandbox runner for AI coding agents. Curb your AI's enthusiasm.

Runs each tool in an isolated [Podman](https://podman.io/) container, mounting your current project as the workspace. The container image is built automatically on first run and cached for subsequent runs. curb rebuilds the tool layer when the tool has a new release. Configuration and credentials are mounted from the host so they persist across invocations.

The project directory is mounted at the same path as on the host, with symlinks resolved. So Claude Code keeps sessions, memory and prompt history per project. Container and host sessions of one project share them. curb refuses a directory that would hide paths the container needs. Examples are `/`, your home directory and anything under `/usr`.

> [!NOTE]
> Earlier versions mounted every project at `/workspace`. Old sessions and memory of all projects stay in `~/.claude/projects/-workspace/`. Move them to the new project folders by hand.

## Installation

```sh
make install
```

To install a specific tool:

```sh
make -C claude install
make -C copilot install
```

The host needs `catatonit`, the init process that podman runs with `--init`. On Fedora and RHEL it is only a weak dependency of podman:

```sh
sudo dnf install catatonit
```

The host also needs `flock` from util-linux.

Ctrl+Z stops the tool inside the container, and nothing resumes it. To resume it, run this from another terminal:

```sh
podman kill --signal CONT <container>
```

`podman ps` shows the container name.

## Features

- **Isolation** — the tool runs in a container with access only to the current directory and its config, nothing else on the host.
- **Custom base images** — layer any tool on top of a Debian/Ubuntu or RHEL/Fedora/UBI image to provide the exact toolchain your project needs.
- **Per-project configuration** — commit a `curb.conf` (written by `curb init`) or `.config/curb.conf` to pin the base image for a project. If both exist, `curb.conf` wins.
- **Extra mounts** — mount additional host directories into the container, read-only by default, with `-m/--mount` or `MOUNTS` in `curb.conf`. A mount goes to the host path of its source unless `SRC:DEST` names another path.
- **SELinux-aware** — volume mounts are labelled correctly for SELinux hosts (Fedora, RHEL).

> [!NOTE]
> Earlier versions mounted extra mounts at `/mnt/<basename>` by default. Use `SRC:/mnt/<name>` to keep the old path.

> [!WARNING]
> All tools run in **no-confirmation mode** (`--dangerously-skip-permissions` for Claude, `--yolo` for Copilot), meaning they execute commands without asking. The container limits the blast radius to the current directory, but it does **not** make this fully safe. Prompt injection attacks can still instruct the tool to exfiltrate the contents of your working directory.

## Updating the image

At each start curb checks for a new release of the tool. If there is one, curb rebuilds the tool layer first. You see the build output and wait. The image turns off the tool's own updater. Its download would be lost when the container exits. To turn the update off, set `AUTO_UPDATE=false` in `curb.conf` or pass `--no-auto-update`. Parallel starts build only once.

The check can fail, for example without network. Then curb prints one line and starts the current image. If the update fails, curb shows the error and waits for a key press. Then it starts the old image. curb does not wait under `--no-run` or without a terminal. Ctrl+C during the update skips it.

`--rebuild` rebuilds the image without cache. Its value says how deep the rebuild goes:

| Level | Rebuilds | Downloads |
|---|---|---|
| `tool` (default) | the tool only | the tool |
| `curb` | everything curb adds to the base image: system packages, the user account and the tool | all system packages and the tool |
| `base` | the same as `curb`, after pulling the base image again | the same as `curb`, plus the base image if the registry has a newer one |

`base` fails for a base image that exists only locally.

`--no-run` builds the missing images. It also updates the tool layer unless the update is off. With `--rebuild` it rebuilds the image instead. Then it exits without starting the tool. The exit code is not zero if the check or the update failed. It ignores arguments after `--`. So a script can add it to any command line it already uses.

To avoid the wait at the first start of the day, run `--no-run` from cron:

```sh
0 3 * * * ~/.local/bin/curb claude -C ~/projects/myapp --no-run
```

One line per tool and base image is enough.

After a build curb removes its old images that have no tag. An image in use by a running container stays until a later build.

> [!NOTE]
> Images built by earlier versions of curb have no curb labels. curb never removes them. `--rebuild=curb` builds the images again with labels. Then run `podman image prune` once by hand to remove the old ones. It removes every image without a tag, not only those of curb.

> [!NOTE]
> Earlier versions of `--rebuild` rebuilt the system packages too. Use `--rebuild=curb` for that now.

## Tools

### [claude](claude/)

Runs [Claude Code](https://claude.ai/code). Mounts `~/.claude` and `~/.claude.json` from the host for session and config persistence.

```sh
curb claude                                     # launch in the current directory
curb claude -C ~/projects/myapp                 # launch in a specific directory
curb claude -b ghcr.io/myorg/dev:latest         # use a custom base image
curb claude -m ~/datasets                       # mount read-only at its host path
curb claude -m /srv/cache:/cache:rw             # mount read-write at /cache
curb claude --no-auto-update                    # start without the update check
curb claude --rebuild                           # reinstall claude without cache
curb claude --rebuild=base                      # rebuild the whole image
curb claude --no-run                            # update without starting claude
curb claude -- --model claude-opus-4-6          # pass arguments directly to claude
```

### [copilot](copilot/)

Runs [GitHub Copilot CLI](https://github.com/github/copilot.vim). Mounts `~/.copilot` from the host for authentication and config persistence.

```sh
curb copilot                                    # launch in the current directory
curb copilot -C ~/projects/myapp                # launch in a specific directory
curb copilot -b ghcr.io/myorg/dev:latest        # use a custom base image
curb copilot --rebuild                          # reinstall copilot without cache
```

## License

This project is under the [MIT License](LICENSE).
