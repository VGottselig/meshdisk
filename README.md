<img src="website/favicon.svg" alt="" width="72" align="right">

# MeshDisk

Distributed, encrypted backup for small groups who know each other – family, friends, a
small office. Everyone provides some storage and in return backs up their data with the
others.

- **Built on Syncthing:** transfer, encryption and file versions come from
  [Syncthing](https://syncthing.net), open source since 2013 and in use worldwide. MeshDisk
  organises the group on top of it and ships Syncthing unchanged.
- **Encrypted at the others:** whoever holds copies only sees encrypted blocks – no file
  names, no folder names, not even what the folder is called.
- **No central server:** the devices coordinate through a shared folder and distribute the
  copies themselves (rendezvous hashing). If a device fails permanently, its copies are
  redistributed.
- **A single secret:** the recovery key. All passwords are derived from it. With it you get
  everything back after a total loss.
- **Trash instead of instant deletion:** deleted and changed files stay restorable for a
  configurable time (30 days by default) at the members holding your copy.
- **Several devices per account:** e.g. back up the PC and provide storage on the NAS. Your
  own backups never end up on your own devices.
- **Sync with your own devices:** backed-up folders can additionally be kept as normal files
  on your other devices, synced in both directions – like OneDrive, without a cloud.

Technology: a Docker image with [Syncthing](https://syncthing.net) (transfer, "untrusted
devices" encryption, file versions at the holders) and MeshDisk itself: a single Go program
(agent and web UI) that can also be built for Windows and macOS.
Website: [meshdisk.com](https://meshdisk.com) (source in `website/`, deployed with every release).
Live demo – join with your own device, reset every night: [livedemo.meshdisk.com](https://livedemo.meshdisk.com)
(source in the branch [`livedemo`](https://github.com/VGottselig/meshdisk/tree/livedemo), kept on top of
`main` automatically).
Image: [`gottselig/meshdisk`](https://hub.docker.com/r/gottselig/meshdisk) on Docker Hub.
Background: [docs/CONCEPT.md](docs/CONCEPT.md).

> **Status: prototype.** Good enough for trying out and testing, not yet meant as the only
> backup of important data.

---

## Installation

**Download for Windows and Linux:** get the app from the
[latest release](https://github.com/VGottselig/meshdisk/releases/latest), Syncthing is included.

- Windows: [MeshDisk-Setup.exe](https://github.com/VGottselig/meshdisk/releases/latest/download/MeshDisk-Setup.exe)
  (installer), [MeshDisk-portable.zip](https://github.com/VGottselig/meshdisk/releases/latest/download/MeshDisk-portable.zip)
  (portable: unpack anywhere, the data stays in the folder `data` next to `MeshDisk.exe`)
  or the [MSIX package](https://meshdisk.com/MeshDisk.appinstaller) (open the downloaded file; Windows then updates MeshDisk by itself)
  (Windows installs it only once [MeshDisk.cer](https://github.com/VGottselig/meshdisk/releases/latest/download/MeshDisk.cer)
  is trusted: open it, "Install Certificate", Local Machine, "Place all certificates in the
  following store", "Trusted People")
- Linux (Ubuntu, Debian, Raspberry Pi OS):
  [meshdisk_amd64.deb](https://github.com/VGottselig/meshdisk/releases/latest/download/meshdisk_amd64.deb) ·
  [meshdisk_arm64.deb](https://github.com/VGottselig/meshdisk/releases/latest/download/meshdisk_arm64.deb) ·
  [meshdisk_armhf.deb](https://github.com/VGottselig/meshdisk/releases/latest/download/meshdisk_armhf.deb) (32-bit Raspberry Pi OS),
  install with `sudo apt install ./meshdisk_amd64.deb`

The app sits in the tray and opens the web interface in the browser.

**Docker install (NAS, server, Raspberry Pi):** every member runs **one container** on a machine that is on as often as possible (NAS, home
server, Raspberry Pi or your own PC). Requirement: Docker with Compose.

```bash
mkdir meshdisk && cd meshdisk
curl -fsSLO https://raw.githubusercontent.com/VGottselig/meshdisk/main/docker-compose.yml
nano docker-compose.yml                       # adjust the /sources path and password (see below)
mkdir -p data/{config,hold} && sudo chown -R 1000:1000 data
docker compose up -d
```

### Windows

`MeshDisk-Setup.exe` from the [releases](https://github.com/VGottselig/meshdisk/releases)
installs MeshDisk for the current user (no administrator rights) with Syncthing included.
MeshDisk then runs in the background with an icon in the notification area: click it to open
the web UI in the browser (only reachable from this computer), right-click for status,
"Start with Windows" and "Quit". Folders to back up and storage locations can be anywhere on
the computer. Settings, recovery key and the copies of others are in `%LOCALAPPDATA%\MeshDisk`
and stay when uninstalling; the log is `%LOCALAPPDATA%\MeshDisk\meshdisk.log`. The installer is
not signed yet, so Windows asks once ("More info" → "Run anyway").

The image [`gottselig/meshdisk`](https://hub.docker.com/r/gottselig/meshdisk) on Docker Hub
(amd64, arm64 and armv7) is published with every release: `:latest` or a fixed version `:X.Y.Z`. Update
with `docker compose pull && docker compose up -d`. To build it yourself instead, clone the
repository and replace `image:` with `build: .` in `docker-compose.yml`.

Then open `http://<host>:22080`. The setup wizard asks for everything needed: name, recovery
key, group (found a new one or join), folders, storage.

The [`docker-compose.yml`](docker-compose.yml) at a glance – everything marked **[optional]**
can stay commented out:

```yaml
# MeshDisk – one device of the group.
#
#   [required]     must stay like this or be adjusted
#   [recommended]  should be set
#   [optional]     can stay commented out
#
# Only what the container needs to run is here. Everything else – name, group, folders,
# storage – is set in the web UI. It is stored in ./data/config and survives restarts and
# updates.
#
# Start:   docker compose up -d
# Update:  docker compose pull && docker compose up -d

services:
  meshdisk:
    image: gottselig/meshdisk:latest    # or a fixed version, e.g. gottselig/meshdisk:0.3.0
    # build: .                          # [optional] build the image yourself from a clone of the repository
    container_name: meshdisk
    restart: unless-stopped
    # user: "1000:1000"                 # [optional] user/group ID inside the container – must own the
                                        #   files under /sources and ./data (chown data to it as well)

    ports:
      - "22080:22080"                   # [required] web UI: http://<host>:22080
                                        #   port taken? change only the left number, e.g. "9999:22080"
      - "22000:22000/tcp"               # [recommended] Syncthing: others can connect directly.
      - "22000:22000/udp"               #   Works without, but often slower (via relay servers).
    # network_mode: host                # [optional] instead of "ports": full discovery in the LAN

    environment:
      TZ: Europe/Berlin                 # [recommended] time zone for times shown in the web UI
      # MESHDISK_GUI_PASSWORD: "..."   # [optional] login: user admin + this password.
                                        #   Without = web UI without login (meant for a home network).
                                        #   Set it if other devices in the network must not read along
                                        #   (the web UI shows the recovery key) or when accessed via a
                                        #   reverse proxy. ASCII only; write $ as $$.
      # MESHDISK_ADDRESS: "tcp://my-address.example:22000"
                                        # [optional] only if port 22000 is forwarded in the router
      # MESHDISK_GUI_PORT: "22080"      # [optional] port inside the container, only needed with network_mode: host
      # MESHDISK_ST_GUI_PASSWORD: "..." # [optional] Syncthing UI on port 8384 for troubleshooting
                                        #   (then also add "8384:8384" under ports)

    volumes:
      # create the folders first: mkdir -p data/{config,hold}
      #                           sudo chown -R 1000:1000 data
      - ./data/config:/config           # [required] key, settings, device ID – never delete!
      - ./data/hold:/data/hold          # [required] copies of the others (size: what you provide)
      # - /mnt/disk2/meshdisk:/data/hold2   # [optional] another storage location, e.g. a second disk

      # Folders you CAN back up from. Mounting does not mean backing up – you pick the folders
      # (and any subfolder) in the web UI, so mount high up: your home, a whole disk or a NAS
      # volume. Several lines are fine, each shows up as its own folder under /sources.
      # Writable, so that restores can go back there: MeshDisk always creates a new folder
      # restored-… and never overwrites anything. The files must belong to user 1000 – if your
      # user has another ID (command: id -u), set it under user: above.
      # A device that only provides storage (e.g. a NAS) needs none.
      - /home/me:/sources/home          # [adjust] e.g. /volume1:/sources/volume1 on a NAS
```

### Good to know

- **How backing up works:** every change goes to the others encrypted right away; they keep
  deleted and overwritten versions as long as the trash period (30 days by default). Needs
  **no extra space** on your device, but full size plus every old version at the others.
  Single files and versions are restored under *Restore* as long as a member holding your copy
  is reachable.
- **Language:** the web UI is in English by default; switch to **DE** at the top right (the
  browser remembers it). Translations: `internal/web/static/i18n/de.json` – fixed texts and
  patterns with placeholders `{1}`, `{2}` …, including messages from the agent. If an entry is
  missing, the English text is shown. Texts of a special build only (the live demo) go into
  `de.extra.json` next to it, which main does not have.
- **Save the recovery key in a password manager.** Without it your backups are useless after
  losing the device, and nobody in the group can recover it.
- **Make the emergency card** (*Settings → Recovery key*): the recovery key plus a few devices
  of the group, as text and QR code to print. After a total loss a new device finds the group
  with it and is let in as your device – nobody has to invite you. MeshDisk warns when the
  devices on the card are gone and a new card is due.
- **Joining a group:** a member creates an invite code under *Overview → Members → Invite
  someone* (valid once, 7 days) and sends it to you. You paste it in the wizard and are
  admitted automatically by any member that is online – the one who invited you need not be.
  Without a code it also works via the device IDs – then in both directions.
- **Another device of your own:** choose *Another device for my account* in the wizard and
  enter your recovery key or emergency code. Every member checks that the device belongs to your
  account and lets it in. In the same local network your other devices also find it by
  themselves (UDP broadcast on port 22027; a container needs `network_mode: host` for that);
  elsewhere use the emergency code or an invite code.
- **Restarts and updates:** all settings are in `data/config` and survive restarts, even
  recreating the container. The wizard only starts as long as no recovery key is stored.
- **Your folders on your other devices (sync):** every backed-up folder can additionally be kept
  on your own devices as normal files, synced in both directions – like OneDrive, only without a
  cloud. Only what is backed up can be shared.
  - **MeshDisk devices of your account** see the folders of each other automatically and pick
    under *My folders* which ones they take – nothing to set up on the device that backs them up.
    The plain files come from that device, so it has to be reachable for syncing.
  - **Devices running only Syncthing** (laptop, tablet …) are added with their device ID under
    *Settings → Own devices for sharing* and ticked per folder under *What to back up*. Other
    members of the group never get plain text; their device IDs are rejected.
  - **Connecting:** add the device, add this device in Syncthing there, tick it under *What to
    back up* and save, then accept the offer there – preferably into an empty folder. Another
    MeshDisk device of your account shows the offer in the overview.
  - **Both directions** only if the folder is writable (the template mounts `/sources` without
    `:ro`); otherwise changes only go from the original to the devices (the web UI points this
    out).
  - **Deleting applies everywhere.** A file comes back from the backup (trash).
  - **Conflicts:** if the same file is changed on two devices while they are not connected, both
    versions are kept (`…sync-conflict-…`); the overview shows this.
  - **Disconnecting:** untick – the files stay on both sides. When reconnecting, anything
    deleted on one side in the meantime may come back.
- **More folders or disks:** the container only sees what is mounted under `volumes`. Add a new
  volume, run `docker compose up -d`, then select it in the web UI.
- **What is set where:** the Compose file only covers running the container (ports, volumes,
  password, address). Name, group, folders and storage are set once in the web UI –
  they end up in `data/config`.
- **Without a browser, e.g. a NAS nobody ever touches:** mounting an existing `config` folder is
  enough; with a recovery key in it no wizard starts, and the device keeps running with its
  settings (moving to new hardware, recreated container). Only use the `config` folder of *this*
  device – a copy from another device would be the same device twice (same device ID). If that
  happens anyway, MeshDisk notices within a few minutes: the container that was already running
  stays the device. The copy continues as a separate device of your account (new device ID, name
  e.g. `emil-2`, no folders, 0 GB) and is invited into the group automatically by the original.
  Nothing is deleted – the old contents of `config` are in `config/copy-…`, data copied along in
  `hold` stays where it is.
- **Who may do what?** Every device signs its entries in the group folder with the key of its
  Syncthing installation; forged or replayed entries are ignored and shown as a warning. So
  nobody can throw another member out of the group. What is possible:
  - **Exclude for me** (member list): you no longer connect to the device, hold nothing for it,
    and your backups do not go there. Affects only you, is visible to everyone and reversible.
  - **Leave:** *Leave group* takes effect right away. The others are told if one of them is
    reachable; the copies you held for them are rebuilt among themselves, like after a failure.
  - **Remove own devices**, e.g. a lost one: only for devices of your account and only once
    their backups are continued by another device.
  - Devices gone for more than 90 days are hidden in the member list (expandable).
- **Security:** without `MESHDISK_GUI_PASSWORD` the web UI is reachable without login – meant for
  a home network with trusted devices. It shows the recovery key: if guests or unknown devices
  are in the same network, set a password. Never expose it directly to the internet – for access
  on the go use a VPN or a reverse proxy with HTTPS (then with a password).

---

## Try the demo

The demo starts five devices on one machine (anna, bernd, carla, dora, dora-pc) with sample
data and shortened deadlines. Requirement: Linux or WSL with Docker and Docker Compose, `curl`,
`python3` (only for the demo script).

```bash
git clone https://github.com/VGottselig/meshdisk.git
cd meshdisk/testbed
./up.sh
```

Then in the browser:

| Device | Web UI | Role |
|---|---|---|
| anna | http://localhost:18081 | founder, **not set up yet** – the setup wizard starts here |
| bernd, carla | :18082, :18083 | back up documents and photos, "sometimes off" |
| dora | :18084 | home server, always on |
| dora-pc | :18085 | second device in dora's account, only backs up |

To try out: `docker compose stop dora` simulates a failure (redistribution after ~2 minutes),
`./status.sh bernd` shows the group from bernd's point of view. The procedure after a total
loss is described in [testbed/README.md](testbed/README.md).
Tear down: `docker compose down -v`.

---

## Restore

- **Single files:** *Restore* → choose the folder → pick a version of a file (deleted files
  included) → *Restore* → choose where to (suggested: the folder the file comes from). The file
  lands in a new folder `restored-<date>-<time>` there; nothing is overwritten. This works as
  long as a member holding your copy is reachable.
- **After a total loss:** reinstall MeshDisk, choose **"Replace a lost device"** in the wizard
  and enter the emergency code from your emergency card – the device finds the group and is let
  in without an invitation (with just the recovery key you need an invite code). The old
  device's backups appear under *Restore*:
  *Download* → choose where to – they land decrypted as normal files in a new folder
  `restored-…`. Move them where they belong, select the folders again under *What to back up* →
  *Mark as lost*.
- **Targets must be writable:** restores only go to folders under `/sources` that are mounted
  without `:ro` and belong to the container's user (1000 by default, see `user:`).

## Command line

```bash
docker exec meshdisk meshdisk id                 # own device ID
docker exec meshdisk meshdisk status             # group status
docker exec meshdisk meshdisk key [confirm]      # show/confirm the recovery key
docker exec meshdisk meshdisk invite <ID> <name> # invite someone
docker exec meshdisk meshdisk join <ID|code>     # join a group
docker exec meshdisk meshdisk leave              # leave the group right away
docker exec meshdisk meshdisk version            # version number
```

## Development

Requirement: [Go](https://go.dev) 1.27 or later.

```bash
go test ./...                                      # tests
go build -o meshdisk ./cmd/meshdisk                # build the program
GOOS=windows GOARCH=amd64 go build ./cmd/meshdisk  # e.g. for Windows
docker build -t meshdisk .                         # Docker image
```

Layout: `cmd/meshdisk` (command line, start), `internal/agent` (main loop, status, shares,
real-time, recovery), `internal/placement` (distribution, accounts, states),
`internal/reconcile` (Syncthing desired/actual reconciliation), `internal/mesh` (group folder,
signatures), `internal/realtime` (version lists, name encryption), `internal/heal` (restart
stuck folders),
`internal/web` with `static/index.html` (web UI, embedded into the program).

Paths outside Docker can be set via environment variables: `MESHDISK_CONFIG`,
`MESHDISK_HOLD_DIR`, `MESHDISK_SOURCES_ROOT`,
`MESHDISK_STORAGE_ROOT`; `syncthing` is looked up next to the program or in the `PATH` (or
`MESHDISK_SYNCTHING`).

## Disclaimer

MeshDisk is provided as is, without any warranty (see sections 15 and 16 of the
[GNU AGPL-3.0](LICENSE)). To the extent permitted by law, no liability is accepted for loss of
data, for damage to devices or data, or for any consequential damage arising from its use.
Keep a second backup of anything important. Every member of a group is responsible for their
own data and for what they store or share. MeshDisk is an independent project and not
affiliated with the Syncthing project.

## License

MeshDisk is free software under the [GNU Affero General Public License v3.0](LICENSE)
(AGPL-3.0): using, changing and passing it on is explicitly allowed. Whoever passes on a
modified version or offers it to others as a service must also disclose its source code under
the AGPL.

The Docker image contains, unchanged:
- [Syncthing](https://syncthing.net) – Mozilla Public License 2.0,
  source code: <https://github.com/syncthing/syncthing>; license text in
  `/usr/share/licenses/syncthing/LICENSE` (image) and `syncthing-LICENSE.txt` (Windows app)

The MeshDisk program also contains the Go standard library and `golang.org/x/crypto`,
`golang.org/x/sys` (BSD-3-Clause) as well as `miscreant.go` (MIT). The web UI ships the fonts
[Inter](https://github.com/rsms/inter) and
[Space Grotesk](https://github.com/floriankarsten/space-grotesk) (SIL Open Font License 1.1,
license texts in `internal/web/static/fonts/`).

The image is based on the official `alpine` image (Alpine Linux). It includes programs under
GPL-2.0 (including busybox, apk-tools); their source code is available from Alpine:
<https://gitlab.alpinelinux.org/alpine/aports>.
