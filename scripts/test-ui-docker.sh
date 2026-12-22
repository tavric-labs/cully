#!/usr/bin/env bash
# Disposable desktop browser -> frontend -> task-server -> fake harness smoke.
set -euo pipefail
: "${RUNNER_TEMP:?run only on an isolated CI runner}"
cd "$(dirname "$0")/.."
fixture=$(mktemp -d "$RUNNER_TEMP/cully-ui-docker.XXXXXX")
network="cully-ui-smoke-${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
server="$network-server"
frontend="$network-frontend"
cleanup() {
  docker rm -f "$frontend" "$server" >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
  rm -rf "$fixture"
}
trap cleanup EXIT
mkdir -p "$fixture/state/cully" "$fixture/repo" "$fixture/bin"
git -C "$fixture/repo" init -q -b main
git -C "$fixture/repo" -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm 'Fixture' --allow-empty
# Public synthetic access code, confined to this disposable loopback fixture.
code=cully-browser-docker-fixture-169
printf '%s' "$code" > "$fixture/state/cully/ui-token"
printf 'CLAUDE_CODE_OAUTH_TOKEN_1=synthetic-fixture-only\n' > "$fixture/state/tokens.env"
chmod 600 "$fixture/state/cully/ui-token" "$fixture/state/tokens.env"
cat > "$fixture/bin/claude" <<'FAKE'
#!/bin/sh
case " $* " in
  *' --version '*) echo '2.1.332 (fixture)'; exit 0 ;;
  *' --help '*) echo '--input-format --output-format --permission-mode --settings --verbose --include-partial-messages'; exit 0 ;;
esac
printf '%s\n' '{"type":"system","subtype":"init"}'
while IFS= read -r line; do
  printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"working"}]}}'
  printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"turn done"}'
done
FAKE
chmod 755 "$fixture/bin/claude"
docker build -f Dockerfile.ui --target server --build-arg "CULLY_UID=$(id -u)" --build-arg "CULLY_GID=$(id -g)" -t cully-ui-server:smoke .
docker build -f Dockerfile.ui --target frontend -t cully-ui-frontend:smoke .
docker network create "$network" >/dev/null
docker run -d --name "$server" --network "$network" --network-alias task-server \
  --init --security-opt no-new-privileges:true --cap-drop ALL \
  -e CULLY_STATE_DIR=/state/cully \
  -v "$fixture/state:/state" -v "$fixture/repo:/workspaces/repo" \
  -v "$fixture/bin/claude:/usr/local/bin/claude:ro" \
  cully-ui-server:smoke --addr 0.0.0.0:7777 --quiet --agent claude \
  --tokens /state/tokens.env --repo /workspaces/repo --memory local --no-conflict-alerts >/dev/null
docker exec "$server" sh -c 'getent passwd "$(id -u)" >/dev/null'
test "$(docker exec "$server" id -u)" = "$(id -u)"
docker run -d --name "$frontend" --network "$network" --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true -p 127.0.0.1::7777 \
  cully-ui-frontend:smoke --addr 0.0.0.0:7777 --backend http://task-server:7777 --loopback-host >/dev/null
binding=$(docker port "$frontend" 7777/tcp)
url="http://$binding"
ready=false
for attempt in {1..60}; do
  if curl -fsS -H "Authorization: Bearer $code" "$url/api/info" >/dev/null; then ready=true; break; fi
  sleep 1
done
if [[ "$ready" != true ]]; then docker logs "$server"; docker logs "$frontend"; exit 1; fi
CULLY_BROWSER_URL="$url" CULLY_BROWSER_CODE="$code" node tests/browser/smoke.mjs
# Resolve the actual worktree from the API: Cully keeps it on the state mount,
# while its common Git directory remains in the source workspace mount.
curl -fsS -H "Authorization: Bearer $code" "$url/api/agents" > "$fixture/tasks.json"
worktree=$(node -e 'const a=JSON.parse(require("fs").readFileSync(process.argv[1])); if(a.length!==1 || a[0].repo!=="/workspaces/repo" || !a[0].worktree) process.exit(1); console.log(a[0].worktree)' "$fixture/tasks.json")
case "$worktree" in /state/cully/*) ;; *) echo "Task worktree is outside the state mount: $worktree" >&2; exit 1;; esac
common=$(docker exec "$server" git -C "$worktree" rev-parse --git-common-dir)
[[ "$common" = /workspaces/repo/.git ]] || { echo "Unexpected common Git directory: $common" >&2; exit 1; }
owner=$(docker exec "$server" stat -c %u "$worktree")
[[ "$owner" = "$(id -u)" ]] || { echo "Worktree owner $owner differs from the selected UID" >&2; exit 1; }
echo 'PASS: selected UID owns a state-mounted worktree linked to the source workspace'
