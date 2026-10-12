#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export POSTGRES_PASSWORD="$(openssl rand -hex 24)"
image=pgvector/pgvector:pg16
docker image inspect "$image" >/dev/null
container="poncis-ddd-metadata-check-$(date +%s)-$$"
cleanup(){ docker rm -f "$container" >/dev/null 2>&1 || true; }
trap cleanup EXIT
docker run -d --name "$container" --tmpfs /var/lib/postgresql/data:rw,size=256m -e POSTGRES_USER=postgres -e POSTGRES_PASSWORD -e POSTGRES_DB=poncis_ddd_metadata_test -p 127.0.0.1::5432 "$image" >/dev/null
ready=false
for attempt in {1..45}; do
  if docker exec "$container" pg_isready -h 127.0.0.1 -U postgres -d poncis_ddd_metadata_test >/dev/null 2>&1; then ready=true; break; fi
  sleep 0.2
done
if [[ "$ready" != true ]]; then echo 'Isolated metadata database did not become ready.' >&2; exit 1; fi
port=$(docker port "$container" 5432/tcp | sed 's/.*://')
export PONCIS_METADATA_TEST_DSN="postgres://postgres:$POSTGRES_PASSWORD@127.0.0.1:$port/poncis_ddd_metadata_test?sslmode=disable"
go test -count=1 -v ./internal/metadata
