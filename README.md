# curb

A working environment for AI coding agents. Curb your AI's enthusiasm.

curb runs an agent in a [Podman](https://podman.io/) container. It has two
goals:

- **Give the agent a working environment.** The container has the toolchains and
  the dependencies that your project needs. You choose the base image.
- **Protect your host from mistakes of the agent.** The agent sees only the
  parts of your host that curb mounts. So an accidental `rm -rf` in the wrong
  place does less damage.

```sh
cd ~/projects/myapp
curb claude
```

curb supports [Claude Code](https://claude.ai/code) and
[GitHub Copilot CLI](https://github.com/github/copilot-cli).

## What curb is not

> [!WARNING]
> **curb is not a security tool.** It does not protect you from a malicious
> agent. An honest agent that follows a malicious text, such as a prompt
> injection, counts as malicious too.

curb is not a jail. It is like a shooting range. Rules and physical barriers
make a dangerous activity safe for visitors who follow the rules.

curb starts each agent with its normal permission checks. You can
[turn them off](#permission-checks). Then the agent does most things without
asking you.

curb does not protect what the agent can reach:

- **Your project.** The agent can change and delete all files there, also in
  `.git`. Commit and push often.
- **The data of the agent.** This is `~/.claude` and `~/.claude.json`, or
  `~/.copilot`. Your sessions on the host and in other projects use the same
  files.
- **Your read-write mounts.**
- **Remote systems.** The network is open. If `SSH_AUTH_SOCK` is set, the agent
  can use your SSH agent, for example to push. `-o no-ssh-agent` prevents this.

A change in these places can take effect on the host later. Git hooks and hooks
of Claude Code are examples.

curb also does not protect you from a reckless configuration. It refuses some
dangerous settings, such as your home as the project directory. It cannot find
all of them. Do not mount critical parts of your host, such as the podman
configuration or the podman socket.

## Installation

curb runs on Linux. It needs `podman` and `catatonit`. On Fedora and RHEL
`catatonit` may be missing:

```sh
sudo dnf install catatonit
```

The build needs Go 1.26 or later:

```sh
make install
```

This installs `curb` to `~/.local/bin`. Set `BIN_DIR` to install it elsewhere.

## Usage

```sh
curb claude                                 # start in the current directory
curb claude -C ~/projects/myapp             # start in another directory
curb claude -b ghcr.io/myorg/dev:latest     # use another base image
curb claude -m ~/datasets                   # add a read-only mount
curb claude -m /srv/cache:/cache:rw         # add a read-write mount at /cache
curb claude -e NODE_ENV=test                # set a variable in the container
curb claude -e API_TOKEN                    # copy a variable from the host
curb claude -o no-ssh-agent,no-sudo         # turn parts of the container off
curb claude -- --model claude-opus-4-6      # pass arguments to the agent
```

`curb copilot` takes the same options. `curb help` lists all of them.

Other users of the host may see the value of `-e NAME=VALUE` in the process
list. Use `-e NAME` for a secret. It keeps the value out of the list.

curb already passes your SSH agent to the container. Do not pass `SSH_AUTH_SOCK`
with `-e`. The host path does not exist in the container.

`-o` turns parts of the container on and off. All parts are on by default:

| Name | Part |
|---|---|
| `ssh-agent` | The SSH agent of the host |
| `git-config` | Your git configuration and `/etc/gitconfig` of the host |
| `editor` | The variable `EDITOR` of the host |
| `sudo` | The use of `sudo` in the container |

`NAME` turns a part on and `no-NAME` turns it off. Separate names with commas or
repeat `-o`. The last one wins. curb skips a part that the host lacks. The
configuration files have no such setting.

With `no-git-config` you can mount another git configuration in its place:

```sh
curb claude -o no-git-config -m ~/agent.gitconfig:/home/$USER/.gitconfig
```

`no-sudo` blocks every program that gains rights through setuid or file
capabilities.

The first start builds an image and takes a while. Later starts reuse it.

In the container:

- The project has the same path as on the host.
- The agent can use `sudo`, for example to install packages.
- Your git configuration is there, read-only.
- Sessions, settings and the login of the agent persist. Everything else outside
  the project and the mounts is lost when the agent exits.

Ctrl+Z stops the agent, and the terminal cannot resume it. Run
`podman kill --signal CONT <container>` in another terminal. `podman ps` shows
the name.

### Permission checks

The agent asks before risky actions, as on the host. An answer such as "don't
ask again" can also apply to later sessions on the host. Allow only what you
would allow there.

Pass the flag of the agent after `--` to turn these checks off:

```sh
curb claude -- --dangerously-skip-permissions
curb copilot -- --yolo
```

Before version 3.0.0 curb passed these flags itself. Add them to your commands
to keep the old behavior. An alias saves typing:

```sh
alias yolo='curb claude -- --dangerously-skip-permissions'
```

Words after this alias go to the agent and not to curb.

Claude Code still asks before dangerous `rm` commands, such as `rm -rf ~`. A
variable together with the flag removes these prompts too:

```sh
curb claude -e CLAUDE_CODE_EVEN_MORE_DANGEROUSLY_SKIP_PERMISSIONS=1 -- --dangerously-skip-permissions
```

This needs Claude Code 2.1.311 or later. A dangerous `rm` can then delete your
project, your read-write mounts and the content of `~/.claude`. This includes
your login, your settings and the sessions of all projects.

## Configuration

curb reads up to three YAML files. Each one is optional:

| File | Purpose |
|---|---|
| `~/.config/curb.yaml` | Your settings for all projects |
| `curb.yaml` in the project | Settings to commit and share |
| `curb.local.yaml` in the project | Your own settings for the project. Add it to `.gitignore`. |

The two project files can also sit in `.config/` of the project. curb reads
`.config/` only if the project directory itself has neither file. So a
`curb.local.yaml` in the project directory hides a shared `.config/curb.yaml`.
Put your local file next to the shared file.

A later file wins over an earlier one. The command line wins over all files.
Mounts are different: the mounts of all files and of the command line add up.

`curb init` writes a commented `curb.yaml` to the current directory. It fails if
one of the project files already exists.

| Key | Value |
|---|---|
| `base-image` | The image to build on. It must belong to the Debian or the Red Hat family. The default is `node:lts-slim`. |
| `auto-update` | `true` or `false`. The default is `true`. |
| `mounts` | A list of extra mounts `SRC[:DEST][:ro\|rw]`. |

```yaml
base-image: fedora:41
auto-update: false
mounts:
  - ~/datasets
  - /srv/shared:/mnt/shared:rw
```

### Mounts

A mount is read-only unless you add `:rw`. A relative `SRC` starts at the
project directory. A leading `~/` means your home.

curb follows symlinks in the path of the project and of `SRC`. `DEST` defaults
to the real path of `SRC`.

curb refuses a project directory or a mount that would break the container or
expose a critical path. The error says what is wrong.

### Approvals

The agent can edit the configuration files of the project. So curb asks before
it uses a new mount from them. It remembers your answer. It asks again when the
mount changes. Read each line before you type `y`.

Your own `~/.config/curb.yaml` and the command line need no approval.

Without a terminal curb cannot ask, so it fails. Start it once in a terminal to
approve. With `--no-run` curb asks nothing.

To take all approvals back, delete `~/.local/state/curb2/approvals`. If
`XDG_STATE_HOME` is set, the directory is `$XDG_STATE_HOME/curb2/approvals`.

## Updates

curb installs a new release of the agent at the next start. If the update fails,
curb starts the old version. To turn updates off, set `auto-update: false` or
pass `--no-auto-update`.

`--rebuild` builds the image again without the cache:

| Option | Rebuilds |
|---|---|
| `--rebuild` | the agent |
| `--rebuild=curb` | everything that curb adds to the base image |
| `--rebuild=base` | the same, after a new pull of the base image |

`--no-run` updates the image and exits without a start. Use it in cron to avoid
the wait in the morning:

```sh
0 3 * * * ~/.local/bin/curb claude -C ~/projects/myapp --no-run
```

### Images of an older curb

curb 2 up to version 2.2.0 used other image names. After the upgrade curb builds
each image once more. This installs the latest release of the agent, also with
`auto-update: false`. curb does not use the old images and does not delete them.

This command lists the old images:

```sh
podman images --filter label=curb2.managed=true --format '{{.Repository}}:{{.Tag}}' |
  grep -E '^localhost/curb2-(common|claude|copilot):uid-[0-9]+-[A-Za-z0-9-]*$'
```

It leaves out the images of the new curb and your own images. To delete the old
images, add `| xargs -r podman rmi` to the command. podman keeps an image that a
container still uses.

## License

This project is under the [MIT License](LICENSE).
