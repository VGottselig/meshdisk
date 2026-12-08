# MeshDisk live demo

A public group visitors can join with their own device: five demo devices `anna_MD` …
`emil_MD` provide 100 MB each. This branch builds MeshDisk as the live demo: every web UI lets
visitors look at everything and create invite codes – nothing else (no settings, no leaving, the
recovery key stays hidden). That is fixed in the code, no setting can switch it off; the devices
are set up from inside the containers through a second API on `127.0.0.1:22081` that is never
published (`docker compose exec anna meshdisk api GET status`). Copies are distributed as usual, also to visitors that provide
storage.

```bash
./up.sh       # build, join, configure (a few minutes)
./reset.sh    # nightly: delete everything, new group with new device IDs
```

Example cron entry: `30 3 * * * /path/to/livedemo/reset.sh >/path/to/livedemo/reset.log 2>&1`

The web UI listens on `127.0.0.1:18281` only; publish it through a reverse proxy, e.g. Traefik:
copy `docker-compose.override.example.yml` to `docker-compose.override.yml`.

## Updating the running demo

This branch is `main` plus the folder `livedemo/` and the live demo protection in the code; the pipeline rebases it onto
`main` after every push. The demo server is a clone of this branch and is updated **only on
request**:

```bash
cd ~/meshdisk-demo
git fetch origin livedemo && git reset --hard origin/livedemo   # history is rewritten by rebases
cd livedemo && docker compose up -d --build
```

`docker-compose.override.yml`, `data/` and the logs are not in git and stay untouched.
