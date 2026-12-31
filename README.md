<div align="center">
  <img src="frontend/public/favicon.svg" alt="Vantage" width="128" />

  # Vantage

  Local-first SSH, VNC, and RDP client with a built-in file manager.

</div>

The file manager covers local paths, live SFTP, and saved remotes such as S3, Cloudflare R2, SMB, NFS, FTP, and WebDAV. The desktop app stores its own inventory. [vantaged](#vantaged) is the same app as a server, for a browser UI and for syncing that inventory between machines.

<p align="center">
  <img src="img/screenshots/tour.webp" alt="A tour of Vantage: home, terminal with SFTP, file manager, command palette, adding a host and snippets" />
</p>

## Screenshots

Click any screenshot to see it full size. All data shown is made up.

<table>
  <tr>
    <td width="50%" align="center">
      <a href="img/screenshots/home.png"><img src="img/screenshots/home.png" alt="Home" /></a>
      <br /><sub>Home</sub>
    </td>
    <td width="50%" align="center">
      <a href="img/screenshots/terminal.png"><img src="img/screenshots/terminal.png" alt="SSH terminal with SFTP" /></a>
      <br /><sub>SSH terminal with SFTP</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <a href="img/screenshots/files.png"><img src="img/screenshots/files.png" alt="File manager" /></a>
      <br /><sub>File manager</sub>
    </td>
    <td width="50%" align="center">
      <a href="img/screenshots/palette.png"><img src="img/screenshots/palette.png" alt="Command palette" /></a>
      <br /><sub>Command palette</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <a href="img/screenshots/add-host.png"><img src="img/screenshots/add-host.png" alt="Adding a host" /></a>
      <br /><sub>Adding a host</sub>
    </td>
    <td width="50%" align="center">
      <a href="img/screenshots/snippets.png"><img src="img/screenshots/snippets.png" alt="Saved snippets" /></a>
      <br /><sub>Saved snippets</sub>
    </td>
  </tr>
</table>

## Features

- **SSH, VNC and RDP in one app**: Connect to all your machines from a single client
- **File manager**: Browse and manage remote storage over S3, Cloudflare R2, SMB, NFS, SFTP, FTP and WebDAV, saved as remotes alongside your hosts
- **Local-first**: The desktop app keeps its own inventory, no server or account needed
- **Browser UI**: Run [vantaged](#vantaged) as a container to use Vantage from any browser
- **Two-way sync**: Replicate folders, hosts, tags, identities, remotes, snippets and known hosts between machines via vantaged
- **Identities and snippets**: Reuse credentials and saved commands across hosts
- **Quick connect and command palette**: Open a one-off session without saving a host, or press Ctrl+Shift+K (Cmd+K on macOS) to jump to hosts and actions
- **SSH tunnels** (desktop app): Forward a random local port to a port on the server, or one it can reach
- **AI assistant** (desktop app): Chat beside an SSH session to diagnose, fix and set up the server, using Claude Code, Grok or Cursor, or any OpenAI-compatible endpoint including local models. It asks before running anything, and destructive commands always ask, even in YOLO mode. What the assistant reads on the server is sent to the model you choose
- **Jump hosts, tags and folders**: Reach machines behind a bastion and keep a long list organised
- **Connection history, API keys, import and export**: See recent sessions, issue scoped keys, and move an inventory as a file
- **Shared files over RDP**: A shared folder is mapped as a drive in RDP sessions
- **Cross-platform**: Windows, macOS and Linux (.deb, Arch and standalone binary)

## Install

Downloads: [GitHub Releases](https://github.com/jdbnet/vantage/releases).

| Platform | Install |
| --- | --- |
| Windows | Run `vantage_*_windows_amd64-setup.exe` |
| macOS (Apple silicon) | Unzip and move **Vantage** to Applications. The build is unsigned: right-click, then Open, the first time |
| Linux (.deb) | `sudo apt install ./vantage_*_amd64.deb`, or the APT repo below |
| Linux (Arch) | `sudo pacman -S vantage` after the pacman repo below |
| Linux (binary) | `chmod +x vantage_*_linux_amd64 && ./vantage_*_linux_amd64` |

### APT

```bash
curl -fsSL https://apt.jdbnet.co.uk/install/stable.sh | sudo bash
sudo apt update
sudo apt install vantage
```

### Pacman

```bash
curl -fsSL https://pacman.jdbnet.co.uk/install/jdbnet.sh | sudo bash
sudo pacman -S vantage
```

The Linux builds need GTK 3 and WebKitGTK 4.1. The bare binary copies itself to `~/.local/share/vantage/` on first launch and adds an application menu entry. No root required.

On first launch, create the operator account, then add identities and hosts.

## Vaults

The desktop app can keep more than one vault. Each vault has its own inventory, operator account, settings, and shared files. Guacd, the accent colour, terminal settings, and the vantaged sync URL belong to the vault that is open.

The data directory you already use stays the default vault. Existing files are not moved. Other vaults are folders under `vaults/` in that directory. `vaults.json` in the same directory records the list and which vault is active. `VANTAGE_DATA_DIR` still selects this home directory only.

The vault control at the bottom of the hosts sidebar, and on the sign-in screen, can switch, add, rename, or remove a vault. Removing a vault takes it off the list. Deleting its files needs a second confirmation. The last vault cannot be removed. Switching closes open sessions and file transfers.

vantaged is still one data directory per process.

## VNC and RDP

VNC and RDP require [guacd](https://guacamole.apache.org/doc/gug/guacamole-docker.html). Vantage does not ship it. Set **guacd address** in Settings (`host:4822`).

On the desktop, run guacd on the same machine. The bind mount must be the desktop shared folder, because that path is the RDP drive:

```bash
docker run -d --name guacd -p 127.0.0.1:4822:4822 \
  --user "$(id -u):$(id -g)" -e HOME=/tmp \
  -v "$HOME/.local/share/vantage/shared:$HOME/.local/share/vantage/shared" \
  guacamole/guacd:1.6.0
```

guacd must run as the same user as Vantage. Otherwise files saved to the drive from inside the guest cannot be read by Vantage.

Leave **Drive path inside guacd** blank when that path matches. If Settings points at vantaged's guacd instead, the guest uses vantaged's `/data/shared`.

**Settings > Remote desktop** has two checks. **Test connection** asks the address whether it is a guacd. **Test shared files** has guacd list the shared folder and save a file into it, so a missing mount or a mismatched user shows up before an RDP session does.

## vantaged

Vantage in Docker, for the browser. Image `ghcr.io/jdbnet/vantaged` on `linux/amd64` and `linux/arm64`.

```yaml
services:
  vantaged:
    image: ghcr.io/jdbnet/vantaged:latest
    ports:
      - "7687:7687"
    volumes:
      - ./data:/data
  guacd:
    image: guacamole/guacd:1.6.0
    user: "65532:65532"
    environment:
      - HOME=/tmp
    volumes:
      - ./data/shared:/data/shared
```

Open `http://127.0.0.1:7687`. vantaged serves plain HTTP unless you pass `--tls-cert` and `--tls-key`, so put it behind a TLS reverse proxy before reaching it over a network. Set **guacd address** to `guacd:4822` and leave **Drive path inside guacd** blank.

vantaged runs as UID 65532, and the compose file runs guacd as the same user so both can read and write the RDP drive. `data` must be owned by 65532 before the first start. A bind mount owned by your user fails with `unable to open database file (14)`.

```bash
mkdir -p data/shared
sudo chown -R 65532:65532 data
```

## Sync

On vantaged, create an API key with the `sync` scope. In the desktop Settings, set the vantaged URL and that key. Folders, hosts, tags, identities, remotes, snippets, and known hosts replicate both ways. For these, the last write wins.

Shared files also sync both ways. If the same file changed on both sides, both are kept: one of them is renamed to `name (conflict <date> <time>).ext`.

Shared files land in the desktop data folder:

- Linux: `~/.local/share/vantage/shared`
- Windows: `%LOCALAPPDATA%\vantage\shared`
- macOS: `~/Library/Application Support/vantage/shared`

## Development

The web UI is Angular (zoneless) with Spartan NG and Tailwind CSS, in `frontend/`. It needs Node.js 26.

```bash
go run ./cmd/vantaged --listen 127.0.0.1:7687   # API
cd frontend && npm ci && npm start              # UI on http://localhost:4200
```

`npm run build` writes to `internal/httpapi/dist`, which the Go binaries embed. Build the frontend before building `vantaged` or the desktop app.

## Licence

Vantage, a local-first SSH, VNC and RDP client  
Copyright (C) 2026 JDB-NET Limited

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
GNU General Public License for more details.

See the [LICENSE](LICENSE) file for the full licence text.
