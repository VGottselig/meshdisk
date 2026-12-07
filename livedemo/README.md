# MeshDisk live demo

A public group visitors can join with their own device: five demo devices `anna_MD` …
`emil_MD` provide 100 MB each. `anna_MD`'s web UI runs with `MESHDISK_LIVEDEMO=1`: visitors can
look at everything and create invite codes – nothing else (no settings, no leaving, the
recovery key stays hidden). Copies are distributed as usual, also to visitors that provide
storage.

```bash
./up.sh       # build, join, configure (a few minutes)
./reset.sh    # nightly: delete everything, new group with new device IDs
```

Example cron entry: `30 3 * * * /path/to/livedemo/reset.sh >/path/to/livedemo/reset.log 2>&1`

The web UI listens on `127.0.0.1:18281` only; publish it through a reverse proxy, e.g. Traefik:
copy `docker-compose.override.example.yml` to `docker-compose.override.yml`.
