<div align="center">

<img src="./assets/ICE_BATH_BANNER_ART.png" alt="icebath" width="100%" />

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="./assets/ICE_BATH_BANNER_TEXT_WHITE.png" />
  <source media="(prefers-color-scheme: light)" srcset="./assets/ICE_BATH_BANNER_TEXT_BLACK.png" />
  <img src="./assets/ICE_BATH_BANNER_TEXT_WHITE.png" alt="icebath" width="520" />
</picture>

<br />

<a href="https://icebath.app"><img src="https://img.shields.io/badge/site-icebath.app-0b0f14?style=for-the-badge&labelColor=0b0f14&color=1c2733" alt="icebath.app" /></a>
<img src="https://img.shields.io/badge/go-1.27-0b0f14?style=for-the-badge&logo=go&logoColor=dfe9f2&labelColor=0b0f14&color=1c2733" alt="go 1.27" />
<img src="https://img.shields.io/badge/linux%20%C2%B7%20macos%20%C2%B7%20windows-amd64%20%C2%B7%20arm64-0b0f14?style=for-the-badge&labelColor=0b0f14&color=1c2733" alt="linux, macos, windows on amd64 and arm64" />

<br />
<br />

<samp>A headless agentic harness and netrunner toolkit for a deep dive beyond the blackwall.</samp>

<br />
<br />

</div>

icebath is an agentic harness that runs as a server. It runs coding and research agents with tools, skills, memory and MCP servers on
the model providers you configure, connects them to chat apps, runs scheduled and webhook jobs, and keeps sessions, schedules and memory
on your own computer. Every capability is a typed Connect RPC, which your icebath client, a Go program or a program in any other
language calls.

The icebath program is that server and its terminal client in one. It takes no arguments:

- **Started in a terminal**, when both stdin and stdout are attached to a terminal, it runs as the terminal client. It connects to the server for your settings folder, or starts an in-process server if none is running.
- **Started without a terminal**, by a service manager, in a container, or with stdin or stdout redirected, it runs as the headless icebath server.

This repository builds and releases the program. The server, its protos and the Go package that runs or reaches it are in
[`lotekrelay/icebath-server`](https://github.com/lotekrelay/icebath-server), and the terminal client draws with
[`lotekrelay/matrix`](https://github.com/lotekrelay/matrix).

## Install

### Install script

Linux, macOS, WSL and Termux:

```sh
curl -fsSL https://icebath.app | sh
```

Windows, in PowerShell:

```powershell
irm https://icebath.app | iex
```

On Termux, run `pkg install -y openssl-tool` first, since the script checks the release signature with openssl.

The script verifies the release signature and checksum and installs the program in `$XDG_DATA_HOME/icebath` or
`~/.local/share/icebath`, in `/usr/local/lib/icebath` when run as root, or in `%LOCALAPPDATA%\Programs\icebath` on Windows. On Linux
and macOS it links `icebath` into a directory on your PATH if one exists. `curl -fsSL https://icebath.app | sh -s -- --help`
lists its options, and `--modify-path` adds the install directory to your shell startup files. In PowerShell,
`& ([scriptblock]::Create((irm https://icebath.app))) -ModifyPath` adds the install directory to your user PATH. If `icebath` is not on
PATH yet, run it using the path printed by the installer and send `/path setup --yes` from your client to add it.

### Package managers

Homebrew, on macOS and Linux:

```sh
brew install --cask lotekrelay/tap/icebath
```

Debian and Ubuntu:

```sh
sudo install -dm755 /etc/apt/keyrings
curl -fsSL https://icebath.app/keys/icebath.gpg | sudo tee /etc/apt/keyrings/icebath.gpg > /dev/null
echo "deb [signed-by=/etc/apt/keyrings/icebath.gpg] https://icebath.app/apt stable main" | sudo tee /etc/apt/sources.list.d/icebath.list
sudo apt update && sudo apt install icebath
```

Fedora and RHEL:

```sh
sudo curl -fsSL https://icebath.app/rpm/icebath.repo -o /etc/yum.repos.d/icebath.repo
sudo dnf install icebath
```

Alpine:

```sh
wget -qO /etc/apk/keys/icebath.rsa.pub https://icebath.app/keys/icebath.rsa.pub
echo https://icebath.app/apk >> /etc/apk/repositories
apk add icebath
```

Arch, from the AUR: `yay -S icebath-bin`, or `yay -S icebath` to build it from source.

Nix: `nix profile add github:lotekrelay/icebath`

WinGet: `winget install lotekrelay.icebath`

Scoop:

```powershell
scoop bucket add lotekrelay https://github.com/lotekrelay/scoop-bucket
scoop install lotekrelay/icebath
```

Chocolatey: `choco install icebath`

PyPI, with the program inside the wheel: `pipx install icebath-server` (or `uv tool install icebath-server`)

mise: `mise use -g github:lotekrelay/icebath`

Go 1.27 or later: `go install -tags goolm github.com/lotekrelay/icebath/v3/cmd/icebath@latest`

### Container

```sh
docker run -d --name icebath -p 127.0.0.1:7433:7433 -e ICEBATH_SERVER_ADDRESS=0.0.0.0:7433 -e ICEBATH_SERVER_TOKEN=<password> -e ICEBATH_UID=$(id -u) -e ICEBATH_GID=$(id -g) -v ~/.config/icebath:/opt/data ghcr.io/lotekrelay/icebath
```

The image runs `icebath` with no arguments. Its settings folder is `/opt/data` (mapped from `~/.config/icebath` above).
`ICEBATH_SERVER_ADDRESS` makes the server listen on all interfaces inside the container so the port published on your host's
`127.0.0.1` can reach it. `ICEBATH_SERVER_TOKEN` sets the server password that clients use, as in the link
`http://icebath:<password>@127.0.0.1:7433` passed to `/server connect`. There is no interactive client inside the container to display
a generated password, so set one explicitly here. `ICEBATH_UID` and `ICEBATH_GID` ensure files written by the server are owned by your user.
`docker-compose.yml` runs the same image on your host network with your settings folder, and `docker-compose.windows.yml` runs
it with a volume and the port published on `127.0.0.1`. Both pass variables from an adjacent `icebath.env` file to the server, so
put `ICEBATH_SERVER_TOKEN` in that file.

### NixOS and Home Manager

The flake's `nixosModules.default` runs the server as a system service (`services.icebath.enable`), natively or in a container
(`services.icebath.container.enable`), with its settings folder in `/var/lib/icebath/icebath`. Its `homeManagerModules.default` puts the
program on PATH (`programs.icebath.enable`) and runs it as your user service (`services.icebath.enable` with
`services.icebath.service.enable`): a systemd user service on Linux, a launchd agent on macOS. `services.icebath.address` sets where the
server listens and `services.icebath.settings` sets any other setting, which the server then reports as managed.
`services.icebath.environmentFiles` brings secrets in from files outside the Nix store, such as `ICEBATH_SERVER_TOKEN=<password>` for
the server password your clients send.

### From source

```sh
git clone https://github.com/lotekrelay/icebath
cd icebath
./setup-icebath.sh
```

`setup-icebath.sh` (`setup-icebath.ps1` on Windows) builds `icebath` in the checkout with Go and installs it with the install script.

## Run it

```sh
icebath
```

In a terminal, this starts the terminal client. It joins your settings folder's server, or starts a server in its own process, and
opens the chat. To run the server from a shell, start the program without a terminal, as in `icebath < /dev/null`. The server
runs until it is stopped, by a termination signal, by `/service stop` from a client, or by its service manager.

### The terminal client

The client opens on Chat. Everything else is a view you open when you need it: Tasks, Automation, Rooms, Models, Tools, Capabilities,
Integrations, Security, Diagnostics and Settings. Ctrl+K opens the command palette, which searches views, sessions, slash commands and
commands such as "Session settings" and "Workspace files". Esc goes back to Chat.

In Chat, type a message to start a session in the folder you started the program in. `/` completes slash commands, `@` completes a
reference to attach, and `!command` runs a shell command without sending it to the model. Approvals, questions and other requests from
the agent appear above the composer.

The same program also serves the web client. It is off until you turn it on in Settings > Server.

| Key | Action |
| --- | --- |
| Ctrl+K | Command palette: views, sessions, slash commands, and actions |
| Ctrl+B | Sessions sidebar |
| Ctrl+N | New chat |
| Alt+V | Hands-free voice |
| Alt+D | Dictate message |
| Alt+N | Notifications |
| Alt+T | Dark or light theme |
| Alt+. | Emergency stop, from anywhere, including over a dialog |
| Esc | Closes a dialog, returns to Chat, or stops the running response |
| ? | Keyboard shortcuts |
| Ctrl+Q | Quit |

- **Settings folder.** The server uses the directory named by `ICEBATH_HOME`. Without it, the server uses the `icebath` folder inside your
  user config directory: `$XDG_CONFIG_HOME/icebath` or `~/.config/icebath` on Linux, `~/Library/Application Support/icebath` on macOS,
  `%APPDATA%\icebath` on Windows. Only one server can serve a settings folder at a time. If another icebath server is already running
  for that folder, startup exits with an error. It takes over only from a process running an embedded server or from a server left running
  by an older icebath version.
- **Profile.** A settings folder holds profiles, each with its own settings, keys, and sessions. Setting `ICEBATH_HOME` to a path ending in
  `profiles/<name>` starts the server on that profile; otherwise `ICEBATH_PROFILE` selects it. Without either, the server starts on the
  profile set in `profiles.start`, or `default`. Clients choose which profile each request targets, so one server serves every profile in its folder.
- **Address.** The server listens on `server.address`, `127.0.0.1:7433` by default (local machine only).
  `ICEBATH_SERVER_ADDRESS` in the server's environment overrides it. To accept connections from other hosts, set `server.address` to a
  reachable address such as `0.0.0.0:7433` and restart the server. On startup, the server prints its listen address to stderr.
- **Password.** The server generates a password on first start and stores it in the secret setting `server.token`. To choose one
  yourself (for example, in a container or on a headless host), set `ICEBATH_SERVER_TOKEN` in the server's environment, in the
  administrator's `.env` (`/etc/icebath` or `ICEBATH_MANAGED_DIR`), or in the `.env` next to the `icebath` binary. A profile's keys file
  never sets it. While the variable is set, the server accepts only that password, never saves it, and refuses changes to `server.token`.
  Once the variable is unset, the saved password applies again (or the server generates a new one on next start).

`/launchers add <profile>` writes a launcher, a script in your user bin folder (`~/.local/bin`), that starts the icebath program on that
profile.

## Keep it running

From a client on the server host, send:

```
/service install --start
```

The server writes a service for this settings folder to your computer's own service manager (a systemd user unit, or a runit or s6
service, on Linux, a launchd agent on macOS, a scheduled task or a Startup folder entry on Windows) and starts it. That service starts
the icebath program with no arguments when you sign in. `--boot` keeps it running while you are signed out, and `--manual` starts it
only when asked. `/service` shows the service, and `/service stop`, `/service start`, `/service restart` and `/service remove` manage
it. A program does the same through `DaemonService`. The container and the Nix modules above run the server under Docker, Podman,
systemd or launchd instead. The service starts the server without your shell's variables, and its service file never stores a
secret, so a password you chose with `ICEBATH_SERVER_TOKEN` applies under the service only when the service manager gives the server
that variable. Otherwise the server takes its saved password.

## Reach the server

A client on the server host does not need the password: it proves through the settings folder's private control channel that it
runs as your account on that host. A client on another computer sends the server password to the server's address. `/server` shows
the password and the address to a client on the server host or one that connected with the password, and `/server link` gives the
link a client on another computer connects with, such as `http://icebath:PASSWORD@192.168.1.20:7433`. `/server connect <link>` saves a
server for a profile, and the terminal client then uses that server for the profile. When no client runs on the server host,
start the server with `ICEBATH_SERVER_TOKEN` set to a password you choose, and the first client connects with that password.

Any program can be a client. The [server's README](https://github.com/lotekrelay/icebath-server#readme) covers the Go package
`github.com/lotekrelay/icebath-server/v2`, the protos for every other language, the HTTP API for tools that speak OpenAI's protocols,
and the MCP endpoint.

## Uninstall

- **Install script, on Linux and macOS:** send `/uninstall program` from your icebath client. It lists everything that will be stopped and
  removed; re-run the command with `--confirm <token>` (using the confirmation token it prints) to remove the program, its symlinks, the
  PATH entries added by the installer, and the background service.
- **Install script, on Windows:** use Apps and Features, which removes the program, its background service, profile launchers, and PATH
  entry, or send `/uninstall program` as above.
- **Package managers:** `brew uninstall --cask icebath`, `sudo apt remove icebath`, `sudo dnf remove icebath`, `apk del icebath`,
  `sudo pacman -R icebath-bin`, `nix profile remove icebath`, `winget uninstall --id lotekrelay.icebath --exact`,
  `scoop uninstall icebath`, `choco uninstall icebath`, `pipx uninstall icebath-server`.
- **Settings, sessions, and keys** remain in the settings folder after uninstalling the program. `/uninstall data` removes them while keeping
  the program, `/uninstall everything` removes both, and `@profile` restricts either command to specific profiles. Run these before
  removing the program with a package manager (which leaves the settings folder intact). Programmatic callers can use `UninstallService.Plan`
  and `UninstallService.Run`.

## Build and release

`go.mod` pins the server and matrix versions, and releases are built from those exact versions. To develop against local checkouts of
either repository, place them next to this repository and add a `go.work` file (ignored by Git):

```
go 1.27.0

use (
	.
	../icebath-server
	../matrix
)
```

- `make build` builds `dist/icebath`, and `make dev` builds and runs it.
- `make test` runs the tests.
- `make notices` regenerates `THIRD_PARTY_NOTICES` from the modules required by `go.mod` (ignoring `go.work`). Run it after updating
  `go.mod`: every release package includes this file.
- `make release` tags the next release, and `make setup` prepares the signing keys and secrets needed for releases.

Releases pull several assets from the pinned server module in `go.mod`: the tools that verify checksums, build Python wheels, and generate
channel archives and site docs, plus the sandbox image and container lockfiles. The Nix flake reads its service modules from the same server
commit.

## License

MIT. `THIRD_PARTY_NOTICES` lists the third-party code in the program with its licenses.
