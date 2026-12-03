#!/usr/bin/env bash
#
# Runs the local build of WeKnora (app + frontend) on the development
# network.
#
# The development compose file starts the infrastructure only: postgres,
# redis, the document reader and the rest. The app and the frontend are
# started here from the images built out of the working tree, so a change in
# the source is visible without publishing an image.
#
#   docker compose -f docker-compose.dev.yml up -d   # the infrastructure
#   scripts/dev-chatbi.sh                            # the app and the frontend
#
# The images have to exist first:
#
#   docker compose build app frontend
#
# The environment comes from .env, so the same database, the same Redis and
# the same secrets are used as the rest of the development stack.
set -euo pipefail

cd "$(dirname "$0")/.."

IMAGE_TAG="${WEKNORA_VERSION:-local-chatbi}"
# The network the development infrastructure is on. It is detected from the
# postgres container, because the development compose may run under a project
# name of its own and the network is named after it.
detect_network() {
  if [ -n "${WEKNORA_DEV_NETWORK:-}" ]; then
    echo "$WEKNORA_DEV_NETWORK"
    return
  fi
  for container in WeKnora-postgres-dev WeKnora-postgres; do
    if docker inspect "$container" >/dev/null 2>&1; then
      docker inspect "$container" --format '{{json .NetworkSettings.Networks}}' \
        | python3 -c "import json,sys; print(list(json.load(sys.stdin).keys())[0])"
      return
    fi
  done
  echo ""
}

NETWORK="$(detect_network)"
APP_CONTAINER="${APP_CONTAINER:-WeKnora-app}"
FRONTEND_CONTAINER="${FRONTEND_CONTAINER:-WeKnora-frontend}"
APP_PORT="${APP_PORT:-18081}"
FRONTEND_PORT="${FRONTEND_PORT:-80}"

if [ ! -f .env ]; then
  echo "no .env: copy .env.example and fill it in" >&2
  exit 1
fi

if ! docker network inspect "$NETWORK" >/dev/null 2>&1; then
  echo "the network $NETWORK does not exist; start the infrastructure first:" >&2
  echo "  docker compose -f docker-compose.dev.yml up -d" >&2
  exit 1
fi

echo "restarting the app and the frontend from wechatopenai/weknora-*:$IMAGE_TAG"

docker rm -f "$APP_CONTAINER" "$FRONTEND_CONTAINER" >/dev/null 2>&1 || true

# The app reaches the infrastructure by service name: the development
# compose gives postgres and redis those aliases on this network.
docker run -d \
  --name "$APP_CONTAINER" \
  --network "$NETWORK" \
  --network-alias app \
  --add-host host.docker.internal:host-gateway \
  --env-file .env \
  -e DB_DRIVER=postgres \
  -e DB_HOST=postgres \
  -e DB_PORT=5432 \
  -e REDIS_ADDR=redis:6379 \
  -e CHATBI_ENABLED="${CHATBI_ENABLED:-true}" \
  -p "${APP_PORT}:8080" \
  "wechatopenai/weknora-app:$IMAGE_TAG" >/dev/null

# The frontend serves the built assets and proxies the API to the app.
docker run -d \
  --name "$FRONTEND_CONTAINER" \
  --network "$NETWORK" \
  --network-alias frontend \
  -p "${FRONTEND_PORT}:80" \
  "wechatopenai/weknora-ui:$IMAGE_TAG" >/dev/null

echo "the app is on http://127.0.0.1:${APP_PORT}, the frontend on http://127.0.0.1:${FRONTEND_PORT}"
