#!/usr/bin/env bash
set -euo pipefail

# 由 PostgreSQL 官方 entrypoint 在空数据卷初始化时执行。
: "${APP_DB_USER:?}"
: "${APP_DB_PASSWORD:?}"
: "${DB_INIT_USER:?}"
: "${DB_INIT_PASSWORD:?}"

if [[ "$APP_DB_USER" == "$DB_INIT_USER" || "$APP_DB_USER" == "$POSTGRES_USER" || "$DB_INIT_USER" == "$POSTGRES_USER" ]]; then
    echo 'runtime、initializer、admin 三种数据库角色必须不同。' >&2
    exit 1
fi

psql -X -q --set=ON_ERROR_STOP=1 \
    --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
    --set=runtime_user="$APP_DB_USER" \
    --set=runtime_password="$APP_DB_PASSWORD" \
    --set=init_user="$DB_INIT_USER" \
    --set=init_password="$DB_INIT_PASSWORD" \
    --set=database_name="$POSTGRES_DB" <<'SQL'
BEGIN;
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'runtime_user', :'runtime_password') \gexec
SELECT format('CREATE ROLE %I LOGIN PASSWORD %L', :'init_user', :'init_password') \gexec

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SELECT format('CREATE SCHEMA app AUTHORIZATION %I', :'init_user') \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I, %I', :'database_name', :'runtime_user', :'init_user') \gexec
SELECT format('GRANT USAGE ON SCHEMA public TO %I, %I', :'runtime_user', :'init_user') \gexec
SELECT format('GRANT USAGE ON SCHEMA app TO %I', :'runtime_user') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA app GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %I', :'init_user', :'runtime_user') \gexec
SELECT format('ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA app GRANT USAGE, SELECT ON SEQUENCES TO %I', :'init_user', :'runtime_user') \gexec
SELECT format('ALTER ROLE %I IN DATABASE %I SET search_path = app, public', :'runtime_user', :'database_name') \gexec
SELECT format('ALTER ROLE %I IN DATABASE %I SET search_path = app, public', :'init_user', :'database_name') \gexec
COMMIT;
SQL

# 防止初始化脚本失败后，下次容器启动误报数据库已经就绪。
touch "$PGDATA/.bootstrap-complete"
