#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export POSTGRES_PASSWORD="$(openssl rand -hex 24)"
image=pgvector/pgvector:pg16
docker image inspect "$image" >/dev/null
container="poncis-migration-test-$(date +%s)-$$"
cleanup(){ docker rm -f "$container" >/dev/null 2>&1 || true; }
trap cleanup EXIT
docker run -d --name "$container" --label poncis.temporary=migration-tests \
 --tmpfs /var/lib/postgresql/data:rw,size=256m -e POSTGRES_USER=postgres \
 -e POSTGRES_PASSWORD -p 127.0.0.1::5432 "$image" >/dev/null
ready=false
for attempt in {1..45};do
 if docker exec "$container" pg_isready -q -U postgres;then ready=true;break;fi
 sleep 0.2
done
if [[ "$ready" != true ]];then echo 'Isolated migration database did not become ready.' >&2;exit 1;fi
for database in poncis_ddd_metadata_test poncis_ddd_import_test;do
 docker exec "$container" createdb -U postgres "$database"
done
docker exec "$container" psql -q -v ON_ERROR_STOP=1 -U postgres -d poncis_ddd_import_test \
 -c 'CREATE SCHEMA app; CREATE ROLE poncis_import_runtime NOLOGIN;'
# SQL is the target contract; the two Go modules remain independent.
for schema_file in ../backend/db/*.sql;do
 docker exec -i "$container" psql -q -v ON_ERROR_STOP=1 -U postgres -d poncis_ddd_import_test < "$schema_file"
done
port="$(docker port "$container" 5432/tcp | sed 's/.*://')"
export PONCIS_METADATA_TEST_DSN="postgres://postgres:$POSTGRES_PASSWORD@127.0.0.1:$port/poncis_ddd_metadata_test?sslmode=disable"
export PONCIS_IMPORT_TEST_DSN="postgres://postgres:$POSTGRES_PASSWORD@127.0.0.1:$port/poncis_ddd_import_test?sslmode=disable"
go test -count=1 ./...
