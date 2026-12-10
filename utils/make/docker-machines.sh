#!/usr/bin/env bash
# Runs one gad server and two machines as Linux containers on one Docker network, each with its own hostname, home,
# machine ID and git checkout: `make test-docker`. It follows docs/servers.md, with socat serving TLS in front of gad serve, as a reverse proxy would. Each
# machine joins, works a task in a session of its own, and pushes or pulls a plan file; then the server's records are
# checked, and a revoked machine is refused. Between those, each machine runs gad daemon poll with a stand-in claude, and
# questions sent from the server's page go to one of them: to the machine that
# last changed the plan, to the other once that one is gone, and back to the user when the run's daemon dies. That takes
# about 3 minutes. Needs Docker; not part of make ci.
#
# Usage: utils/make/docker-machines.sh
#   KEEP=1       leave the containers running afterwards, with the server's page on http://localhost:$PAGE_PORT
#   PAGE_PORT    where the page is published (default: the 9th of this worktree's ports, from .config/gad/env). The API
#                is published on the port after it.
set -euo pipefail
cd "$(dirname "$0")/../.."

docker info >/dev/null 2>&1 || { echo "docker-machines: Docker isn't running; start it (Docker Desktop on a Mac, `sudo systemctl start docker` on Linux) and try again" >&2; exit 1; }
if [ -z "${PAGE_PORT:-}" ]; then
  base=$(sed -n 's/^GAD_PORT_BASE=//p' .config/gad/env 2>/dev/null || true)
  PAGE_PORT=$(( ${base:-8030} + 8 ))
fi
API_PORT=$(( PAGE_PORT + 1 ))
[ -f go/web/dist/index.html ] || echo "docker-machines: no go/web/dist (make ui): the server's page will only say how to build it" >&2

id=gm$$
net=$id-net
server=$id-server
tmp=$(mktemp -d)
cleanup() {
  if [ "${KEEP:-}" = 1 ]; then
    echo "kept: the page is on http://localhost:$PAGE_PORT/machines; remove with: docker rm -f $server $id-studio $id-travel && docker network rm $net"
  else
    docker rm -f "$server" "$id-studio" "$id-travel" >/dev/null 2>&1 || true
    docker network rm "$net" >/dev/null 2>&1 || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

step() { printf '== %s\n' "$*"; }
fail() { echo "docker-machines: FAIL: $*" >&2; exit 1; }

# A static Linux gad for Docker's architecture, and the image around it.
case $(docker info --format '{{.Architecture}}') in
  aarch64 | arm64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) fail "unknown Docker architecture $(docker info --format '{{.Architecture}}')" ;;
esac
step "build gad for linux/$arch"
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go -C go build -o "$tmp/gad" .
cp utils/make/docker-machines/Dockerfile "$tmp/"
docker build -q -t gad-machines:test "$tmp" >/dev/null

docker network create "$net" >/dev/null
# run <name> <hostname> [docker run flags]: a machine, idle until the script runs commands on it.
run() {
  local name=$1 host=$2
  shift 2
  docker run -d --name "$name" --hostname "$host" --network "$net" "$@" gad-machines:test >/dev/null
}

# The server: gad serve on its own 127.0.0.1, its API behind socat with TLS for the other machines (as a reverse proxy would).
# This computer's browser gets the page and the API without TLS, each published on the port gad listens on, since the
# page calls the API on that port and the API refuses a page at any other. serve.hosts lets the name "server" through.
step "start the server"
run "$server" server -p "127.0.0.1:$PAGE_PORT:7001" -p "127.0.0.1:$API_PORT:7002"
srv() { docker exec -i -e GAD_SESSION=human "$server" "$@"; }
srv sh -c 'mkdir -p /root/.config/gad /certs && printf "[serve]\nhosts = [\"server\"]\n\n[update]\nauto = false\n" > /root/.config/gad/config.toml'
srv openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=server \
  -addext subjectAltName=DNS:server -keyout /certs/key.pem -out /certs/cert.pem 2>/dev/null
docker cp "$server:/certs/cert.pem" "$tmp/cert.pem"
srv gad plans create <go/testdata/plans/basic.json >/dev/null
echo '{"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Record the machine"}' | srv gad tasks create >/dev/null # 1.3
docker exec -d "$server" sh -c 'gad serve --port '"$PAGE_PORT"' --api-port '"$API_PORT"' >/root/serve.log 2>&1'
docker exec -d "$server" socat OPENSSL-LISTEN:7000,fork,reuseaddr,cert=/certs/cert.pem,key=/certs/key.pem,verify=0 "TCP:127.0.0.1:$API_PORT"
docker exec -d "$server" socat TCP-LISTEN:7001,fork,reuseaddr "TCP:127.0.0.1:$PAGE_PORT"
docker exec -d "$server" socat TCP-LISTEN:7002,fork,reuseaddr "TCP:127.0.0.1:$API_PORT"
for i in $(seq 50); do
  srv wget -qO- "http://127.0.0.1:$API_PORT/api/version" >/dev/null 2>&1 && break
  [ "$i" = 50 ] && { srv cat /root/serve.log; fail "gad serve didn't start"; }
  sleep 0.2
done

# The machines: each names the server in its global config, trusts its certificate, joins with a code, and has a
# checkout of its own.
on() { # on <machine> <command...>: in the machine's checkout, as an agent's session of that machine
  local m=$1
  shift
  docker exec -i -w "/root/shop" -e GAD_SESSION="agent-$m" -e SSL_CERT_FILE=/certs/cert.pem "$id-$m" "$@"
}
for m in studio travel; do
  step "join $m"
  run "$id-$m" "$m"
  docker exec "$id-$m" mkdir -p /certs /root/.config/gad
  docker cp "$tmp/cert.pem" "$id-$m:/certs/cert.pem"
  docker exec "$id-$m" sh -c 'printf "[server]\nname = \"box\"\n\n[servers.box]\nurl = \"https://server:7000\"\n\n[update]\nauto = false\n" > /root/.config/gad/config.toml'
  branch=feat/$m
  docker exec "$id-$m" sh -c "git init -q -b main /root/shop && cd /root/shop && git -c user.email=t@example.com -c user.name=t commit -q --allow-empty -m init && git checkout -q -b $branch && git remote add origin https://github.com/acme/shop.git"
  code=$(srv gad machines invite --expires 5m | srv jq -r .code)
  on "$m" gad machines join box "$code" >/dev/null || fail "$m couldn't join"
done

step "work on both machines"
on studio gad tasks start basic:1.3 >/dev/null
on studio gad tasks finish basic:1.3 --log "Done on studio." >/dev/null
on travel gad tasks start basic:2B.1 >/dev/null
on travel gad sync pull basic >/dev/null
on travel sed -i '1s/^# Basic Plan/# Basic Plan, edited on travel/' plans/basic.md
on travel gad sync push plans/basic.md >/dev/null

# check <what> <jq filter> <command...>: what the command prints on the server passes the filter.
check() {
  local what=$1 filter=$2
  shift 2
  local out
  out=$(srv "$@") || fail "$what: $* failed"
  echo "$out" | srv jq -e "$filter" >/dev/null || { echo "$out" >&2; fail "$what"; }
  echo "ok: $what"
}
step "check the server's records"
check "the machines, by their hostnames" \
  '[.machines[] | {slug, host}] | (map(.slug) | contains(["studio", "travel"])) and (map(select(.slug == "travel")) | .[0].host == "travel")' \
  gad machines list
check "1.3 finished on studio, in its checkout and branch" \
  '.task.status == "completed" and .task.worked_in.machine.name == "studio" and .task.worked_in.host == "studio" and .task.worked_in.directory == "~/shop" and .task.worked_in.branch == "feat/studio"' \
  gad tasks get basic:1.3
check "2B.1 in progress on travel" \
  '.task.status == "in_progress" and .task.worked_in.machine.name == "travel" and .task.worked_in.branch == "feat/travel"' \
  gad tasks get basic:2B.1
check "travel's push saved the title" '.plan.title == "Basic Plan, edited on travel"' gad plans get basic
check "studio's changes name it" '[.changes[]] | length > 0' gad changes list --machine studio
check "the machine page lists both, and what travel has in progress" \
  '[.machines[] | select(.name == "travel") | .in_progress[].task] == ["2B.1"]' \
  wget -qO- "http://127.0.0.1:$API_PORT/api/machines"

step "start a client daemon on each machine"
for m in studio travel; do
  docker cp utils/make/docker-machines/claude "$id-$m:/usr/local/bin/claude"
  docker exec -d -w / -e GAD_SESSION=daemon -e SSL_CERT_FILE=/certs/cert.pem "$id-$m" gad daemon poll
done
page=http://localhost:$PAGE_PORT
api=http://localhost:$API_PORT
[ "$(curl -sf "$page/config.json" | srv jq .api_port)" = "$API_PORT" ] || fail "the page doesn't say the API is on $API_PORT"
[ "$(curl -s -o /dev/null -w '%{http_code}' "$page/api/plans")" = 404 ] || fail "the page's port answers /api"
echo "ok: the page's port has no API, and says where it is"
on travel gad plans create --slug redirects <utils/make/docker-machines/question.md >/dev/null 2>&1 || fail "travel couldn't store a plan"

# eventually <what> <seconds> <path> <jq filter>: what the API returns passes the filter within that time.
eventually() {
  local what=$1 secs=$2 path=$3 filter=$4 out=
  for _ in $(seq "$secs"); do
    out=$(curl -sf "$api$path" || true)
    if echo "$out" | srv jq -e "$filter" >/dev/null 2>&1; then
      echo "ok: $what"
      return
    fi
    sleep 1
  done
  echo "$out" >&2
  fail "$what"
}
# send <note>: send question B1 back with the note, as the page does, and submit it to an agent.
send() {
  local at
  question() { curl -sf "$api/api/plans/redirects" | srv jq -r '.questions[0].question.updated_at'; }
  at=$(question)
  curl -sf -H "Origin: $page" -H 'Content-Type: application/json' -d "{\"option\":\"clarify\",\"note\":\"$1\",\"updated_at\":\"$at\"}" \
    "$api/api/plans/redirects/questions/B1/answer" >/dev/null || fail "couldn't answer B1"
  at=$(question)
  curl -sf -H "Origin: $page" -H 'Content-Type: application/json' -d "{\"questions\":[{\"task\":\"B1\",\"updated_at\":\"$at\"}]}" \
    "$api/api/plans/redirects/agent" | srv jq -e '.refused == []' >/dev/null || fail "B1 wasn't sent"
}
replied() { echo "[.. | strings | select(test(\"Stand-in on $1\"))] | length > 0"; }

eventually "both daemons are polling" 40 /api/machines '[.machines[] | select(.polling) | .name] | sort == ["studio", "travel"]'

step "a question goes to the machine that last changed the plan"
send "Where are they defined?"
# Not checked while it runs: the stand-in replies at once, so the run may be over before anything looks. The reply
# says where it ran.
eventually "travel's agent replied" 40 /api/plans/redirects "$(replied travel)"

step "with that machine gone, the other one takes it"
docker exec "$id-travel" pkill -9 -f 'gad daemon poll'
eventually "travel counts as gone after a minute" 90 /api/machines '[.machines[] | select(.polling) | .name] == ["studio"]'
send "And on the other machine?"
eventually "studio's agent replied" 40 /api/plans/redirects "$(replied studio)"

step "a daemon that dies mid-run gives the question back"
send "HANG until killed"
eventually "studio is running it" 40 /api/plans/redirects/agent '.runs[0] | .machine == "studio" and .state == "running"'
docker exec "$id-studio" pkill -9 -f 'gad daemon poll'
eventually "the question came back" 100 /api/plans/redirects/agent '.runs[0] | .state == "failed" and .detail == "studio stopped answering."'

step "revoke travel"
srv gad machines revoke travel >/dev/null
if out=$(on travel gad plans list 2>&1); then fail "travel still ran a command after its revoke: $out"; fi
case $out in *revoked*) echo "ok: travel is refused: ${out%%;*}" ;; *) fail "travel's refusal doesn't say it was revoked: $out" ;; esac
on studio gad plans list >/dev/null || fail "studio was refused too"
echo "ok: studio still works"

echo "docker-machines: PASS"
