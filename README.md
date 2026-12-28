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

- **Started in a terminal**, with its standard input and its standard output both one, it is the terminal client. It joins your
  settings folder's server, or starts a server in its own process when nothing serves the folder.
- **Started without a terminal**, by a service manager, in a container or with its input or output redirected, it is the icebath server.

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
`~/.local/share/icebath`, in `/usr/local/lib/icebath` when it runs as root, or in `%LOCALAPPDATA%\Programs\icebath` on Windows. On Linux
and macOS it links `icebath` from a folder on your PATH when it finds such a folder. `curl -fsSL https://icebath.app | sh -s -- --help`
lists its options, and `--modify-path` adds the folder to your shell startup files. In PowerShell,
`& ([scriptblock]::Create((irm https://icebath.app))) -ModifyPath` adds the install folder to your user PATH. When the program is not on
PATH yet, start it by the path the installer prints and send `/path setup --yes` from your icebath client to put it there.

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

The image runs the icebath program with no arguments. Its settings folder is `/opt/data`, here your own `~/.config/icebath`.
`ICEBATH_SERVER_ADDRESS` makes the server listen on every interface inside the container, which the port published on your computer's
`127.0.0.1` reaches. `ICEBATH_SERVER_TOKEN` is the server password you choose, which your clients send, as in the link
`http://icebath:<password>@127.0.0.1:7433` that `/server connect` takes. No client runs beside the server in the container to show
a password the server generated, so choose it here. `ICEBATH_UID` and `ICEBATH_GID` make the files the server writes yours.
`docker-compose.yml` runs the same image on your computer's network with your own settings folder, and `docker-compose.windows.yml` runs
it with a volume and the port published on `127.0.0.1`. Both pass the variables in an `icebath.env` file beside them to the server, so
`ICEBATH_SERVER_TOKEN` goes in that file.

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

Type a message to start a session with the agent in the folder you started the program in. `/` completes slash commands, and `@`
attaches a file or a folder. You can also drag a file onto the terminal to attach it, and a pasted link to a pull request or an issue
shows a preview. The agent's requests appear above the message field: approvals, questions, passwords for sudo, codes for a browser,
values that a skill needs and connections to MCP servers.

Every part of the server has a view: sessions and their storage, settings, profiles, providers and models, scheduled jobs, runs,
hooks and webhooks, the task board, chat apps, bots and rooms, skills, MCP servers, extensions and their widgets, voice, memory,
backups, updates, the doctor, the logs and more. You can open a view from the Ctrl+K list or with the slash command that manages the
same part. Views show the server's data as tables, forms and live logs. The view "All server calls" lists every
server call, including calls without a place in another view.

| Key | Action |
| --- | --- |
| Ctrl+K | Lists every view, every slash command and the open view's actions |
| Ctrl+R | Shows earlier sessions |
| Ctrl+N | Starts a new session |
| Ctrl+L | Returns to the chat from any view |
| Esc | Closes a dialog, or goes back from a view |
| Ctrl+C | Stops the reply, or clears the message field. Press it twice to quit |
| Ctrl+Q | Quits. It asks first when a session is still working |
| ? | Shows the available keys |

Work that takes a while, such as an install or a backup, runs as a task with a log, and keeps running while its log is closed. The
view "This window" has the settings that belong to the program and not to a server: its server connection, whether its new sessions
start with approvals off, and whether agents on another computer's server may use this computer.

- **Settings folder.** The server serves the folder that `ICEBATH_HOME` names. Without it, the server serves the `icebath` folder in your
  user config folder: `$XDG_CONFIG_HOME/icebath` or `~/.config/icebath` on Linux, `~/Library/Application Support/icebath` on macOS,
  `%APPDATA%\icebath` on Windows. One server serves a settings folder at a time. When the program starts for a folder that another
  icebath server already serves, it stops and says that another icebath server serves the folder. It takes the folder over only from a
  program that runs an embedded server, or from a server an older icebath left running.
- **Profile.** A settings folder holds profiles, each with its own settings, keys and sessions. An `ICEBATH_HOME` that ends in
  `profiles/<name>` starts the server on that profile, and otherwise `ICEBATH_PROFILE` picks it. Without either, the server starts on
  the profile the `profiles.start` setting picks, or on `default`. A client picks the profile each call works in, so one server serves
  every profile in its folder.
- **Address.** The server listens at the `server.address` setting, `127.0.0.1:7433` by default, which only this computer reaches.
  `ICEBATH_SERVER_ADDRESS` in the server's environment overrides it. To take clients from other computers, set `server.address` to an
  address they reach, such as `0.0.0.0:7433`, and restart the server. When it starts, it prints its address to standard error.
- **Password.** The server generates its password at its first start and keeps it as the secret setting `server.token`. To choose it
  yourself, as for a server in a container or on a computer where no client runs, set `ICEBATH_SERVER_TOKEN` in the server's
  environment, in the administrator's `.env` (in `/etc/icebath`, or the folder `ICEBATH_MANAGED_DIR` names), or in the `.env` beside
  the icebath program. A profile's keys file never sets it. While the variable is set, the server takes that password and no other,
  never saves it, and refuses to change `server.token`. Once the variable is removed, the saved password applies again, or the server
  generates a new password at its next start.

`/launchers add <profile>` writes a launcher, a script in your user bin folder (`~/.local/bin`), that starts the icebath program on that
profile.

## Keep it running

From a client on the server's computer, send:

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

A client on the server's computer does not need the password: it proves through the settings folder's private control channel that it
runs as your account on that computer. A client on another computer sends the server password to the server's address. `/server` shows
the password and the address to a client on the server's computer or one that connected with the password, and `/server link` gives the
link a client on another computer connects with, such as `http://icebath:PASSWORD@192.168.1.20:7433`. `/server connect <link>` saves a
server for a profile, and the terminal client then uses that server for the profile. When no client runs on the server's computer,
start the server with `ICEBATH_SERVER_TOKEN` set to a password you choose, and the first client connects with that password.

Any program can be a client. The [server's README](https://github.com/lotekrelay/icebath-server#readme) covers the Go package
`github.com/lotekrelay/icebath-server/v2`, the protos for every other language, the HTTP API for tools that speak OpenAI's protocols,
and the MCP endpoint.

## Uninstall

- **Install script, on Linux and macOS:** send `/uninstall program` from your icebath client. It lists what it stops and removes, and
  the same words with `--confirm` and the word it names remove the program, its links, the PATH lines the installer wrote and the
  background service that starts it.
- **Install script, on Windows:** use Apps and Features, which removes the program, the background service that starts it, its profile
  launchers and the PATH entry, or send `/uninstall program` as above.
- **Package managers:** `brew uninstall --cask icebath`, `sudo apt remove icebath`, `sudo dnf remove icebath`, `apk del icebath`,
  `sudo pacman -R icebath-bin`, `nix profile remove icebath`, `winget uninstall --id lotekrelay.icebath --exact`,
  `scoop uninstall icebath`, `choco uninstall icebath`, `pipx uninstall icebath-server`.
- **Settings, sessions and keys** stay in the settings folder after the program goes. `/uninstall data` removes them and keeps the
  program, `/uninstall everything` removes both, and `@profile` limits either to the profiles you name. Send them before you remove the
  program with a package manager, which keeps the settings folder. A program does the same through `UninstallService.Plan` and
  `UninstallService.Run`.

## Build and release

`go.mod` pins the server and matrix, and a release is built from exactly those versions. To work on either beside this repository, keep
their checkouts next to it and add a `go.work` (Git ignores it) that names them:

```
go 1.27.0

use (
	.
	../icebath-server
	../matrix
)
```

- `make build` builds `dist/icebath`, and `make dev` builds and runs it.
- `make test` runs the tests, which include that `THIRD_PARTY_NOTICES` matches the modules `go.mod` requires.
- `make notices` writes `THIRD_PARTY_NOTICES` again after `go.mod` changes.
- `make release` tags the next release, and `make setup` prepares the signing keys and secrets a release needs.

A release takes several things from the server module at the version `go.mod` requires: the tools that verify checksums, build the
wheels, and write the channel archive and the site documents, the sandbox image, and the container image's lockfiles. The Nix flake
takes its service modules from the same server commit.

## License

MIT. `THIRD_PARTY_NOTICES` lists the third-party code in the program with its licenses.
