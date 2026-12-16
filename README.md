# curb

Sandbox runner for AI coding agents. Curb your AI's enthusiasm.

Runs each tool in an isolated [Podman](https://podman.io/) container, mounting your current project as the workspace. The container image is built automatically on first run and cached for subsequent runs. Configuration and credentials are mounted from the host so they persist across invocations.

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

curb builds the image once and then reuses it. The image turns off the tool's own updater. Its download would be lost when the container exits. `--rebuild` rebuilds the image without cache. Its value says how deep the rebuild goes:

| Level | Rebuilds | Downloads |
|---|---|---|
| `tool` (default) | the tool only | the tool |
| `curb` | everything curb adds to the base image: system packages, the user account and the tool | all system packages and the tool |
| `base` | the same as `curb`, after pulling the base image again | the same as `curb`, plus the base image if the registry has a newer one |

`base` fails for a base image that exists only locally.

`--no-run` builds the missing images, or rebuilds them with `--rebuild`, and exits without starting the tool. It ignores arguments after `--`. So a script can add it to any command line it already uses. For example, a nightly job can run:

```sh
curb claude -C ~/projects/myapp --rebuild --no-run
```

After a build curb removes its old images that have no tag. An image in use by a running container stays until a later build.

> [!NOTE]
> Images built by earlier versions of curb have no curb label. So curb does not remove them. Run `podman image prune` once to remove them. It removes every image without a tag, not only those of curb.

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
curb claude --rebuild                           # install the latest claude
curb claude --rebuild=base                      # rebuild the whole image
curb claude --rebuild --no-run                  # rebuild without starting claude
curb claude -- --model claude-opus-4-6          # pass arguments directly to claude
```

### [copilot](copilot/)

Runs [GitHub Copilot CLI](https://github.com/github/copilot.vim). Mounts `~/.copilot` from the host for authentication and config persistence.

```sh
curb copilot                                    # launch in the current directory
curb copilot -C ~/projects/myapp                # launch in a specific directory
curb copilot -b ghcr.io/myorg/dev:latest        # use a custom base image
curb copilot --rebuild                          # install the latest copilot
```

## License

This project is under the [MIT License](LICENSE).
