# Testbed / demo

5 devices, each **one container** with Syncthing (backend), agent and web UI: anna, bernd,
carla, dora (always on, "home server") and dora-pc (second device in dora's account, only backs up,
provides 0 GB). Shortened deadlines: always-on devices offline after 60 s, redistribution after
120 s; devices that are sometimes off after 300 s and 900 s.

```bash
./up.sh                         # build, join via join/invite, sample data
./status.sh [name]              # group status from a participant's point of view
docker compose stop dora        # simulate a failure -> redistribution after ~2 min
docker compose start dora
docker compose down -v          # tear everything down
```

Web UIs: `http://<host>:18081` (anna) … `18084` (dora), `18085` (dora-pc).
Sample data is in `demo/<name>/` and mounted writable as `/sources` (restores go back there).
anna is deliberately not configured (setup wizard); bernd/carla/dora/dora-pc back up
`Documents` and `Photos`.
Syncthing UI only at anna for troubleshooting: `http://<host>:18384`, user `admin`.

## Simulate a total loss (dora-pc)

```bash
docker compose rm -sf dora-pc && docker volume rm mdtest_c5 mdtest_h5   # device gone
docker compose --profile recovery up -d dora-pc-new                                # replacement, port 18086
ID=$(docker compose exec -T dora-pc-new meshdisk id)
docker compose exec -T dora-pc-new meshdisk join "$(docker compose exec -T dora meshdisk id)" tcp://dora:22000
docker compose exec -T dora meshdisk invite "$ID" dora-pc-new tcp://dora-pc-new:22000
curl -s http://127.0.0.1:18084/api/secret     # dora's recovery key (recovery_key)
```

Then `http://<host>:18086`: choose "Replace a lost device" in the wizard and enter dora's key.
The backups of dora-pc appear under *Restore*: Download → choose where to (lands decrypted in a
new folder `restored-…` there) → "Mark as lost". The replacement mounts `demo/dora-pc` as
`/sources`; select the folders again under *What to back up*.

Unit tests: `go test ./...`
