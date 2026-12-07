# MeshDisk demo

A sample family group – five devices of four accounts on one host – whose web UI can be shown
publicly: bernd's device runs with `MESHDISK_READONLY=1`, so visitors can look at everything
but change nothing (no invites, no settings, no restores, the recovery key stays hidden).
The data is made up: random bytes with realistic file names.

```bash
./up.sh                    # build, join, configure, create some history (a few minutes)
docker compose down -v     # tear everything down (data/ stays, delete it by hand)
```

The web UI listens on `127.0.0.1:18182` only. To publish it, put a reverse proxy in front, e.g.
Traefik: copy `docker-compose.override.example.yml` to `docker-compose.override.yml` and set
the host name.
