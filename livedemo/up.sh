#!/usr/bin/env bash
# Sets up the live demo group: five demo devices anna_MD … emil_MD of five accounts, each
# providing 100 MB and backing up a few small sample files. At the end anna_MD's web UI is
# switched to live demo mode (visitors may only create invite codes).
set -euo pipefail
cd "$(dirname "$0")"

# sample data, 10–20 MB per account (made up: random bytes with realistic names)
text() { mkdir -p "$(dirname "$1")"; [ -f "$1" ] || printf '%s\n' "$2" > "$1"; }
blob() { mkdir -p "$(dirname "$1")"; [ -f "$1" ] || head -c "$2" /dev/urandom > "$1"; }
photos() {  # name count – photos of 0.9 to 2.1 MB in two albums
  local i
  for i in $(seq 1 "$2"); do
    if [ $((i % 2)) = 0 ]; then album="2026/Birthday"; else album="2025/Summer holiday"; fi
    blob "data/$1/Photos/$album/IMG_$((4100 + i)).jpg" $((900000 + (i * 137 % 13) * 100000))
  done
}
for n in anna bernd carla dora emil; do
  d=data/$n
  text "$d/Documents/Hello.txt" "Hello from ${n}_MD – a demo device of the MeshDisk live demo."
  text "$d/Documents/Notes.txt" "Shopping: milk, bread, coffee"
  blob "$d/Documents/Tax 2026.pdf" 420000
  blob "$d/Documents/Rental agreement.pdf" 680000
  blob "$d/Documents/Insurance/Car insurance.pdf" 310000
done
photos anna 7; photos bernd 11; photos carla 7; photos dora 9; photos emil 12   # about 10 to 20 MB each
chmod -R a+rwX data

LIVEDEMO=0 docker compose up -d --build

idof() {
  for _ in $(seq 1 60); do
    if id=$(docker compose exec -T "$1" meshdisk id 2>/dev/null </dev/null); then echo "$id"; return; fi
    sleep 2
  done
  echo "Syncthing in $1 does not respond" >&2; exit 1
}
port() { case $1 in anna) echo 18281;; bernd) echo 18282;; carla) echo 18283;; dora) echo 18284;; emil) echo 18285;; esac; }
api() { curl -fsS -X POST -H 'Content-Type: application/json' "http://127.0.0.1:$(port "$1")/api/$2" -d "$3" >/dev/null; }
until curl -fsS http://127.0.0.1:18281/api/status | grep -q '"ready": *true'; do sleep 2; done

configure() {  # name
  api "$1" name "{\"name\":\"${1}_MD\"}"
  api "$1" settings '{"sources":[{"path":"/sources/Documents","copies":2},{"path":"/sources/Photos","copies":2}],"keep_days":7,"availability":"always","storages":[{"path":"/data/hold","offered_gb":0.1}]}'
  api "$1" confirm-recovery '{}'
  api "$1" setup/finish '{}'
}
ANNA=$(idof anna)
echo "Founder anna_MD: $ANNA"
configure anna
for n in bernd carla dora emil; do
  ID=$(idof $n)
  echo "Joining ${n}_MD: $ID"
  configure $n
  docker compose exec -T "$n" meshdisk join "$ANNA" tcp://anna:22000 </dev/null
  docker compose exec -T anna meshdisk invite "$ID" "${n}_MD" "tcp://$n:22000" </dev/null
done

echo "Waiting until the demo folders are at the others …"
for _ in $(seq 1 120); do
  curl -fsS http://127.0.0.1:18281/api/status | python3 -c '
import json,sys; s=json.load(sys.stdin)
ok=len(s["nodes"])==5 and all(sum(1 for r in f["replicas"] if r["target"] and r["pct"]>=100)>=f["copies"] for f in s["folders"])
sys.exit(0 if ok else 1)' && break
  sleep 5
done
docker compose up -d anna   # live demo mode (LIVEDEMO defaults to 1)
echo "Done. Live demo: http://127.0.0.1:18281 (anna_MD)"
