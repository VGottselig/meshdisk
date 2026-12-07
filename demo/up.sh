#!/usr/bin/env bash
# Builds the demo group: five devices of four accounts (dora has a NAS and a PC), joined via
# the normal invite procedure, with sample data and some history (changed and deleted files),
# so the overview, the group graph and the restore view look like a real family.
# At the end bernd's web UI is switched to read-only.
set -euo pipefail
cd "$(dirname "$0")"

# --- sample data (made up: random bytes with realistic names) ----------------------------
blob() { mkdir -p "$(dirname "$1")"; [ -f "$1" ] || head -c "$2" /dev/urandom > "$1"; }
text() { mkdir -p "$(dirname "$1")"; [ -f "$1" ] || printf '%s\n' "$2" > "$1"; }
for n in anna bernd carla dora dora-pc; do
  d=data/$n
  text "$d/Documents/Notes.txt" "Notes of $n"
  text "$d/Documents/Recipes/Pancakes.txt" "Flour, milk, eggs, a pinch of salt."
  blob "$d/Documents/Tax 2026.pdf" 180000
  blob "$d/Documents/Rental agreement.pdf" 240000
  for i in 1 2 3 4 5 6; do blob "$d/Photos/2025/Summer holiday/IMG_04$((10 + i)).jpg" $((150000 + i * 30000)); done
  for i in 1 2 3 4; do blob "$d/Photos/2026/Birthday/IMG_10$((20 + i)).jpg" $((180000 + i * 25000)); done
done
for i in 1 2 3; do blob "data/bernd/Music/Album/Track 0$i.mp3" $((400000 + i * 50000)); done
text "data/bernd/Documents/Draft letter.txt" "Dear landlord, …"
chmod -R a+rwX data

DEMO_READONLY=0 docker compose up -d --build

idof() {
  for _ in $(seq 1 60); do
    if id=$(docker compose exec -T "$1" meshdisk id 2>/dev/null </dev/null); then echo "$id"; return; fi
    sleep 2
  done
  echo "Syncthing in $1 does not respond" >&2; exit 1
}
port() { case $1 in anna) echo 18181;; bernd) echo 18182;; carla) echo 18183;; dora) echo 18184;; dora-pc) echo 18185;; esac; }
api() { curl -fsS -X POST -H 'Content-Type: application/json' "http://127.0.0.1:$(port "$1")/api/$2" -d "$3" >/dev/null; }
until curl -fsS "http://127.0.0.1:18181/api/status" | grep -q '"ready": *true'; do sleep 2; done

configure() {  # name availability GB sources-json
  api "$1" settings "{\"sources\":$4,\"keep_days\":30,\"availability\":\"$2\",\"storages\":[{\"path\":\"/data/hold\",\"offered_gb\":$3}]}"
  api "$1" confirm-recovery '{}'
  api "$1" setup/finish '{}'
}
DOCS_PHOTOS='[{"path":"/sources/Documents","copies":2},{"path":"/sources/Photos","copies":2}]'

ANNA=$(idof anna)
echo "Founder anna: $ANNA"
configure anna always 15 "$DOCS_PHOTOS"
for n in bernd carla dora; do
  ID=$(idof $n)
  echo "Joining $n: $ID"
  docker compose exec -T "$n" meshdisk join "$ANNA" tcp://anna:22000 </dev/null
  docker compose exec -T anna meshdisk invite "$ID" "$n" "tcp://$n:22000" </dev/null
done
configure bernd irregular 8 '[{"path":"/sources/Documents","copies":2},{"path":"/sources/Photos","copies":3},{"path":"/sources/Music","copies":2}]'
configure carla irregular 6 "$DOCS_PHOTOS"
configure dora always 20 "$DOCS_PHOTOS"
# dora-pc: second device of dora's account (same recovery key), only backs up
ID=$(idof dora-pc)
echo "Second device dora-pc: $ID"
docker compose exec -T dora-pc meshdisk join "$(idof dora)" tcp://dora:22000 </dev/null
docker compose exec -T dora meshdisk invite "$ID" dora-pc tcp://dora-pc:22000 </dev/null
KEY=$(curl -fsS http://127.0.0.1:18184/api/secret | python3 -c 'import json,sys; print(json.load(sys.stdin)["recovery_key"])')
api dora-pc recovery-key "{\"key\":\"$KEY\"}"
configure dora-pc irregular 0 "$DOCS_PHOTOS"

# history at bernd, so there are old and deleted versions to restore
echo "Waiting until bernd's folders are at the others …"
for _ in $(seq 1 120); do
  curl -fsS http://127.0.0.1:18182/api/status | python3 -c '
import json,sys; s=json.load(sys.stdin)
ok=s["folders"] and all(sum(1 for r in f["replicas"] if r["target"] and r["pct"]>=100)>=f["copies"] for f in s["folders"])
sys.exit(0 if ok else 1)' && break
  sleep 5
done
printf 'Notes of bernd\n- call the plumber\n' > data/bernd/Documents/Notes.txt
sleep 20
printf 'Notes of bernd\n- call the plumber\n- book the train\n' > data/bernd/Documents/Notes.txt
rm -f "data/bernd/Documents/Draft letter.txt" "data/bernd/Photos/2025/Summer holiday/IMG_0413.jpg"
sleep 20

docker compose up -d bernd   # back to read-only (DEMO_READONLY defaults to 1)
echo "Done. Demo: http://127.0.0.1:18182 (bernd, read-only)"
