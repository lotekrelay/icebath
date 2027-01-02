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

`icebath` is a local agentic harness and server. It runs coding and research agents with tools, skills, memory, and MCP servers on your configured model providers, connects to chat apps, runs scheduled and webhook jobs, and keeps sessions, schedules, and memory on your machine. Every capability is a typed Connect RPC callable from the client, Go, or any language.

The `icebath` binary bundles both server and terminal client and takes no arguments:

- **With a terminal** (stdin and stdout attached): starts the terminal client, connecting to your settings folder's server or starting an in-process server.
- **Without a terminal** (service manager, container, or redirected stdin/stdout): runs the headless server.

This repository builds and releases the binary. The server, protos, and Go package live in [`lotekrelay/icebath-server`](https://github.com/lotekrelay/icebath-server); the terminal client renders with [`lotekrelay/matrix`](https://github.com/lotekrelay/matrix).

## Install

### Install script

Linux, macOS, WSL, and Termux:

```sh
curl -fsSL https://icebath.app | sh
```

Windows (PowerShell):

```powershell
irm https://icebath.app | iex
```

- **Termux:** run `pkg install -y openssl-tool` first for release signature verification.
- **Install paths:** verifies the release signature and checksum, then installs to `$XDG_DATA_HOME/icebath` or `~/.local/share/icebath`, `/usr/local/lib/icebath` (as root), or `%LOCALAPPDATA%\Programs\icebath` (Windows). On Linux and macOS it links `icebath` into an existing directory on `PATH` when available.
- **Options and PATH:** list options with `curl -fsSL https://icebath.app | sh -s -- --help`; pass `--modify-path` to update shell startup files. In PowerShell, run `& ([scriptblock]::Create((irm https://icebath.app))) -ModifyPath` to add it to your user `PATH`. If `icebath` is still not on `PATH`, run it via the printed path and send `/path setup --yes` from the client.

### Package managers

Homebrew (macOS and Linux):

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

Scoop:

```powershell
scoop bucket add lotekrelay https://github.com/lotekrelay/scoop-bucket
scoop install lotekrelay/icebath
```

- **Arch (AUR):** `yay -S icebath-bin`, or `yay -S icebath` (from source)
- **Nix:** `nix profile add github:lotekrelay/icebath`
- **WinGet:** `winget install lotekrelay.icebath`
- **Chocolatey:** `choco install icebath`
- **PyPI** (binary inside wheel): `pipx install icebath-server` or `uv tool install icebath-server`
- **mise:** `mise use -g github:lotekrelay/icebath`
- **Go 1.27+:** `go install -tags goolm github.com/lotekrelay/icebath/v3/cmd/icebath@latest`

### Container

```sh
docker run -d --name icebath -p 127.0.0.1:7433:7433 -e ICEBATH_SERVER_ADDRESS=0.0.0.0:7433 -e ICEBATH_SERVER_TOKEN=<password> -e ICEBATH_UID=$(id -u) -e ICEBATH_GID=$(id -g) -v ~/.config/icebath:/opt/data ghcr.io/lotekrelay/icebath
```

- Runs `icebath` headless with `/opt/data` as its settings folder (mounted from `~/.config/icebath` above).
- `ICEBATH_SERVER_ADDRESS=0.0.0.0:7433` listens on all container interfaces so the published `127.0.0.1:7433` port is reachable.
- `ICEBATH_SERVER_TOKEN` sets the password explicitly (headless containers have no interactive client to print a generated one), used in `/server connect` links like `http://icebath:<password>@127.0.0.1:7433`.
- `ICEBATH_UID` and `ICEBATH_GID` keep server-written files owned by your host user.
- `docker-compose.yml` (host network, local settings folder) and `docker-compose.windows.yml` (volume, port published on `127.0.0.1`) both load an adjacent `icebath.env` file for `ICEBATH_SERVER_TOKEN` and other variables.

### NixOS and Home Manager

- **`nixosModules.default`:** runs a system service (`services.icebath.enable`) natively or in a container (`services.icebath.container.enable`), with settings in `/var/lib/icebath/icebath`.
- **`homeManagerModules.default`:** puts `icebath` on `PATH` (`programs.icebath.enable`) and runs a user service (`services.icebath.enable` with `services.icebath.service.enable`: systemd user unit on Linux, launchd agent on macOS).
- **Options:** `services.icebath.address` sets the listen address; `services.icebath.settings` sets managed config; `services.icebath.environmentFiles` loads secrets outside the Nix store (such as `ICEBATH_SERVER_TOKEN=<password>`).

### From source

```sh
git clone https://github.com/lotekrelay/icebath
cd icebath
./setup-icebath.sh
```

`setup-icebath.sh` (`setup-icebath.ps1` on Windows) builds `icebath` with Go and installs it via the install script.

## Run it

```sh
icebath
```

Run `icebath` in a terminal to open the client, or `icebath < /dev/null` to run the headless server from a shell. Stop a running server with a termination signal, `/service stop`, or its service manager.

### The terminal client

The client opens on **Conversations** (default). Open other views via `Ctrl+K`: **Work**, **Automations**, **Activity**, and **Settings** (General, Security, Integrations, Extensions, Data, System). `Ctrl+K` searches views, sessions, slash commands, and actions such as "Session settings" and "Workspace files".

Type a message in Conversations to start a session in the current working directory. `/` completes slash commands, `@` attaches references, and `!command` runs a shell command without sending it to the model. Agent approvals, questions, and prompts appear above the composer.

The binary also serves the web client (disabled by default; enable it in Settings > Server).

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
| Esc | Close a dialog, return to Conversations, or stop the running response |
| ? | Keyboard shortcuts |
| Ctrl+Q | Quit |

### Configuration

- **Settings folder (`ICEBATH_HOME`):** defaults to `$XDG_CONFIG_HOME/icebath` or `~/.config/icebath` (Linux), `~/Library/Application Support/icebath` (macOS), or `%APPDATA%\icebath` (Windows). Only one server may run per settings folder; startup exits with an error if another is active, taking over only from an embedded server or an older `icebath` version.
- **Profile (`ICEBATH_PROFILE`):** each settings folder holds profiles with separate settings, keys, and sessions. If `ICEBATH_HOME` ends in `profiles/<name>`, that profile is used; otherwise `ICEBATH_PROFILE`, then `profiles.start`, then `default`. One server serves every profile in its folder, and clients target a profile per request. Use `/launchers add <profile>` to write a launcher script in `~/.local/bin` for a profile.
- **Address (`ICEBATH_SERVER_ADDRESS`):** defaults to `server.address` (`127.0.0.1:7433`, local only) and is printed to stderr on startup. `ICEBATH_SERVER_ADDRESS` overrides it. For remote access, set `server.address` to a reachable address (such as `0.0.0.0:7433`) and restart.
- **Password (`ICEBATH_SERVER_TOKEN`):** generated on first start and saved in `server.token`. Override it via `ICEBATH_SERVER_TOKEN` in the server environment, the administrator `.env` (`/etc/icebath` or `ICEBATH_MANAGED_DIR`), or a `.env` beside the `icebath` binary (never in a profile's keys file). While set, only that password is accepted, it is never saved, and changes to `server.token` are rejected; unsetting it restores the saved password (or generates a new one on next start).

## Keep it running

From a client on the server host:

```
/service install --start
```

Registers and starts a background service for the current settings folder in your OS service manager (systemd user unit, runit, or s6 on Linux; launchd agent on macOS; scheduled task or Startup folder entry on Windows).

- **Startup modes:** sign-in (default), `--boot` (runs while signed out), or `--manual` (starts only on demand).
- **Commands:** `/service` (status), `/service start`, `/service stop`, `/service restart`, and `/service remove` (or `DaemonService` programmatically).
- **Environment:** services run without your shell variables and never store secrets in the service file. Pass `ICEBATH_SERVER_TOKEN` through the service manager if needed; otherwise the saved password applies. (Docker/Podman containers and Nix modules manage their own services.)

## Reach the server

Local clients on the server host need no password; they authenticate as your OS account over the settings folder's private control channel. Remote clients authenticate with the server password (on headless hosts with no local client, start with `ICEBATH_SERVER_TOKEN` set).

- `/server` shows the address and password (on the server host or from an authenticated client).
- `/server link` outputs a remote connection link such as `http://icebath:PASSWORD@192.168.1.20:7433`.
- `/server connect <link>` saves a remote server for a profile so the terminal client uses it.

Any program can be a client. See the [server README](https://github.com/lotekrelay/icebath-server#readme) for the Go package (`github.com/lotekrelay/icebath-server/v2`), protos for other languages, OpenAI-compatible HTTP API, and MCP endpoint.

## Uninstall

- **Install script (Linux and macOS):** send `/uninstall program` to preview what will be stopped and removed, then re-run with `--confirm <token>` (using the printed token) to remove the binary, symlinks, installer PATH entries, and background service.
- **Install script (Windows):** use Apps and Features (removes the program, background service, profile launchers, and PATH entry), or send `/uninstall program` as above.
- **Package managers:** `brew uninstall --cask icebath`, `sudo apt remove icebath`, `sudo dnf remove icebath`, `apk del icebath`, `sudo pacman -R icebath-bin`, `nix profile remove icebath`, `winget uninstall --id lotekrelay.icebath --exact`, `scoop uninstall icebath`, `choco uninstall icebath`, `pipx uninstall icebath-server`.
- **Settings, sessions, and keys:** preserved when uninstalling the program. Send `/uninstall data` to remove only data, `/uninstall everything` to remove both, or add `@profile` to restrict either to specific profiles. Run these before uninstalling via a package manager. Programmatic callers can use `UninstallService.Plan` and `UninstallService.Run`.

## Build and release

`go.mod` pins the exact `icebath-server` and `matrix` versions used in releases. To develop against local sibling checkouts, add a gitignored `go.work`:

```
go 1.27.0

use (
	.
	../icebath-server
	../matrix
)
```

- `make build` builds `dist/icebath`; `make dev` builds and runs it.
- `make test` runs the tests.
- `make notices` regenerates `THIRD_PARTY_NOTICES` from `go.mod` (ignoring `go.work`). Run after updating `go.mod`; every release package includes it.
- `make release` tags the next release; `make setup` prepares release signing keys and secrets.

Releases pull checksum tools, Python wheel builders, channel archive and site doc generators, the sandbox image, and container lockfiles from the pinned server module in `go.mod`. The Nix flake reads its service modules from the same server commit.

## License

MIT. `THIRD_PARTY_NOTICES` lists third-party code and licenses included in the program.
