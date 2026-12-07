# MeshDisk

Free, self-hosted backup and sync for family and friends. Everyone provides some storage and
keeps encrypted copies of the others' folders – no cloud, no subscription, no central server.

- **Encrypted at the others:** whoever holds your copies only sees encrypted blocks – no file
  names, no folder names.
- **No central server:** the devices coordinate themselves; if one fails for good, its copies
  are redistributed automatically.
- **One single secret:** a recovery key gets everything back after a total loss.
- **Trash instead of instant deletion:** deleted and changed files stay restorable (30 days by
  default).
- **Real-time or archive per folder**, sync with your own devices, several devices per account.

Website: **[meshdisk.com](https://meshdisk.com)** · Source and full documentation:
**[github.com/VGottselig/meshdisk](https://github.com/VGottselig/meshdisk)**

> **Status:** young project. Well tested, but don't make it the only backup of important data yet.

## Quick start

Requirement: Docker with Compose. Save this as `docker-compose.yml` and adjust the folders you
want to back up:

```yaml
services:
  meshdisk:
    image: gottselig/meshdisk:latest
    container_name: meshdisk
    restart: unless-stopped
    ports:
      - "22080:22080"          # web UI
      - "22000:22000/tcp"      # Syncthing
      - "22000:22000/udp"
    environment:
      TZ: Europe/Berlin
      # MESHDISK_GUI_PASSWORD: "..."   # login for the web UI (user admin)
    volumes:
      - ./data/config:/config        # key, settings – never delete!
      - ./data/repo:/data/repo       # your encrypted backup
      - ./data/hold:/data/hold       # copies of the others
      - ./data/restore:/restore      # restores go here
      - /home/me/Documents:/sources/Documents:ro
      - /home/me/Photos:/sources/Photos:ro
```

```bash
mkdir -p data/{config,repo,hold,restore} && sudo chown -R 1000:1000 data
docker compose up -d
```

Then open `http://<your-device>:22080` – the setup wizard asks for everything else (name,
recovery key, group, folders, storage). Update with `docker compose pull && docker compose up -d`.

All options are explained in the commented
[docker-compose.yml](https://github.com/VGottselig/meshdisk/blob/main/docker-compose.yml).

## Tags

- `latest` – the latest release
- `X.Y.Z` – a fixed version

Platforms: `linux/amd64`, `linux/arm64`.

## Ports and volumes

| | |
|---|---|
| `22080/tcp` | web UI |
| `22000/tcp+udp` | Syncthing (data transfer between the devices) |
| `/config` | recovery key, settings, device ID |
| `/data/repo` | your encrypted backup |
| `/data/hold` | copies held for the others |
| `/restore` | target of restores |
| `/sources/...` | folders you can back up (read-only is fine) |

The container runs as user `1000`.

## License

AGPL-3.0. The image contains [Syncthing](https://syncthing.net) (MPL-2.0) and
[restic](https://restic.net) (BSD-2-Clause) unchanged and is based on Alpine Linux; source code
links are in the [README](https://github.com/VGottselig/meshdisk#license).
