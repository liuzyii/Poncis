#!/usr/bin/env bash
set -euo pipefail
umask 077
deploy_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_dir="$(dirname -- "$deploy_dir")"
state_dir="${XDG_DATA_HOME:-$HOME/.local/share}/poncis"
db_container=poncis-wsl-dev-db
db_volume=poncis_wsl_dev_pg
# Only the HTTP startup receives initializer credentials; its runtime uses a separate pool.
server_env=(env -u PG_ADMIN_PASSWORD -u PONCIS_USER_PASSWORD)
runtime_env=("${server_env[@]}" -u DB_INIT_USER -u DB_INIT_PASSWORD)
frontend_env=("${runtime_env[@]}" -u DB_PASSWORD -u SESSION_SECRET -u LLM_API_KEY
 -u OSS_ACCESS_KEY_ID -u OSS_ACCESS_KEY_SECRET -u OSS_SECURITY_TOKEN -u CDN_URL_KEY_A)

select_env(){
 if [[ -f "$deploy_dir/dev.env" ]];then env_file="$deploy_dir/dev.env"
 elif [[ -f "$deploy_dir/product.env" ]];then env_file="$deploy_dir/product.env"
 else echo '请将 backend/configs/.env.example 复制到 deploy/dev.env 或 product.env。' >&2;return 1;fi
}
load_env(){
 if [[ $# == 0 ]];then select_env;else env_file="$1";fi
 local line key value number=0
 while IFS= read -r line || [[ -n "$line" ]];do
  number=$((number+1));line="${line%$'\r'}"
  [[ "$line" =~ ^[[:space:]]*(#.*)?$ ]] && continue
  if [[ ! "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]];then
   echo "配置文件第 $number 行应使用 KEY=value。" >&2;return 1
  fi
  key="${BASH_REMATCH[1]}";value="${BASH_REMATCH[2]}"
  if [[ ${#value} -ge 2 && ( "$value" == \"*\" || "$value" == \'*\' ) ]];then value="${value:1:${#value}-2}";fi
  export "$key=$value"
 done < "$env_file"
}
random_secret(){ od -An -N32 -tx1 /dev/urandom | tr -d ' \n'; }
ensure_env(){
 local mode="$1" temporary
 if [[ ! -f "$deploy_dir/dev.env" && ! -f "$deploy_dir/product.env" ]];then
  temporary="$(mktemp "$deploy_dir/.$mode.env.XXXXXX")"
  trap 'rm -f -- "$temporary"' EXIT
  cp "$repo_dir/backend/configs/.env.example" "$temporary"
  if [[ "$mode" == dev ]];then
   sed -i -e 's/^DB_HOST=.*/DB_HOST=127.0.0.1/' -e 's/^DB_PORT=.*/DB_PORT=55432/' \
    -e 's/^HTTP_PORT=.*/HTTP_PORT=5173/' -e 's|^APP_PUBLIC_URL=.*|APP_PUBLIC_URL=http://localhost:5173|' \
    -e 's/^WORKER_CONCURRENCY=.*/WORKER_CONCURRENCY=1/' "$temporary"
  fi
  mv -- "$temporary" "$deploy_dir/$mode.env";trap - EXIT
 fi
 select_env
 temporary="$(mktemp "$deploy_dir/.selected.env.XXXXXX")"
 trap 'rm -f -- "$temporary"' EXIT
 sed -e 's/\r$//' \
  -e "s/^PG_ADMIN_PASSWORD=[[:space:]]*$/PG_ADMIN_PASSWORD=$(random_secret)/" \
  -e "s/^DB_PASSWORD=[[:space:]]*$/DB_PASSWORD=$(random_secret)/" \
  -e "s/^DB_INIT_PASSWORD=[[:space:]]*$/DB_INIT_PASSWORD=$(random_secret)/" \
  -e "s/^SESSION_SECRET=[[:space:]]*$/SESSION_SECRET=$(random_secret)/" "$env_file" > "$temporary"
 mv -- "$temporary" "$env_file";trap - EXIT
 load_env
}
compose(){
 local command=(docker compose --project-directory "$deploy_dir" --env-file /dev/null -f "$deploy_dir/compose.yaml")
 "${command[@]}" "$@"
}
frontend_install(){
 if [[ ! -d node_modules || package-lock.json -nt node_modules/.package-lock.json ]];then
  "${frontend_env[@]}" npm ci --no-audit --no-fund
 fi
}
owned_process(){
 local name="$1" pid executable
 [[ -f "$state_dir/$name.pid" ]] || return 1
 pid="$(cat "$state_dir/$name.pid")"
 [[ "$pid" =~ ^[0-9]+$ && -d "/proc/$pid" ]] || return 1
 if [[ "$name" == frontend ]];then
  [[ "$(readlink "/proc/$pid/cwd")" == "$repo_dir/frontend" ]] || return 1
  tr '\0' '\n' < "/proc/$pid/cmdline" | grep -Fq 'node_modules/vite/bin/vite.js'
 else
  executable="$(readlink "/proc/$pid/exe")"
  [[ "$executable" == "$state_dir/poncis" || "$executable" == "$state_dir/poncis (deleted)" ]]
 fi
}
stop_process(){
 local name="$1" pid
 if owned_process "$name";then
  pid="$(cat "$state_dir/$name.pid")";kill -TERM "$pid"
  for ((attempt=0;attempt<120;attempt++));do owned_process "$name" || break;sleep 1;done
  if owned_process "$name";then echo "$name 尚未退出，请稍后重试。" >&2;return 1;fi
 fi
 rm -f -- "$state_dir/$name.pid"
}
port_in_use(){ ss -ltnH "sport = :$1" | grep -q .; }
check_container(){
 [[ "$(docker inspect --format '{{index .Config.Labels "poncis.mode"}}' "$db_container")" == wsl-development ]] || {
  echo '同名容器不属于此开发环境，未修改。' >&2;return 1;
 }
}
start_database(){
 if docker container inspect "$db_container" >/dev/null 2>&1;then
  check_container
  if [[ "$(docker port "$db_container" 5432/tcp)" != "127.0.0.1:$DB_PORT" ]];then
   echo 'DB_PORT 与已有 WSL 数据库不符，请填写匹配的 dev.env；已有库未修改。' >&2;return 1
  fi
  docker start "$db_container" >/dev/null
 else
  if port_in_use "$DB_PORT";then echo "数据库端口 $DB_PORT 已占用。" >&2;return 1;fi
  if docker volume inspect "$db_volume" >/dev/null 2>&1;then
   [[ "$(docker volume inspect --format '{{index .Labels "poncis.mode"}}' "$db_volume")" == wsl-development ]] || {
    echo '同名数据卷不属于此开发环境，未修改。' >&2;return 1;
   }
  else docker volume create --label poncis.mode=wsl-development "$db_volume" >/dev/null;fi
  local pg_env result=0
  pg_env="$(mktemp /tmp/poncis-postgres.XXXXXX)"
  printf 'POSTGRES_DB=%s\nPOSTGRES_USER=postgres\nPOSTGRES_PASSWORD=%s\nAPP_DB_USER=%s\nAPP_DB_PASSWORD=%s\nDB_INIT_USER=%s\nDB_INIT_PASSWORD=%s\n' \
   "$DB_NAME" "$PG_ADMIN_PASSWORD" "$DB_USER" "$DB_PASSWORD" "$DB_INIT_USER" "$DB_INIT_PASSWORD" > "$pg_env"
  docker run --detach --name "$db_container" --label poncis.mode=wsl-development --restart unless-stopped \
   --env-file "$pg_env" -v "$db_volume:/var/lib/postgresql/data" \
   -v "$deploy_dir/postgres-bootstrap.sh:/docker-entrypoint-initdb.d/001-bootstrap.sh:ro" \
   -p "127.0.0.1:$DB_PORT:5432" "${POSTGRES_IMAGE:-pgvector/pgvector:pg16}" >/dev/null || result=$?
  rm -f -- "$pg_env";[[ "$result" == 0 ]] || return "$result"
 fi
 for ((attempt=0;attempt<60;attempt++));do
  if docker exec "$db_container" sh -c 'test -f /var/lib/postgresql/data/.bootstrap-complete && pg_isready -q -U postgres -d "$POSTGRES_DB"';then return;fi
  sleep 1
 done
 echo '数据库尚未就绪，请查看 docker logs poncis-wsl-dev-db。' >&2;return 1
}
wait_process(){
 local name="$1" pid
 for ((attempt=0;attempt<60;attempt++));do
  if owned_process "$name";then
   if "${runtime_env[@]}" "$state_dir/poncis" healthcheck "$name" >/dev/null 2>&1;then return;fi
  else
   # nohup/env may still be executing before /proc reports the application binary.
   pid="$(cat "$state_dir/$name.pid" 2>/dev/null || true)"
   if [[ ! "$pid" =~ ^[0-9]+$ ]] || ! kill -0 "$pid" 2>/dev/null;then
    echo "$name 已退出，请查看 $state_dir/$name.log。" >&2;return 1
   fi
  fi
  sleep 1
 done
 echo "$name 尚未就绪，请查看 $state_dir/$name.log。" >&2;return 1
}
dev(){
 local action="${1:-up}"
 mkdir -p "$state_dir";chmod 700 "$state_dir"
 case "$action" in
 up|restart)
  for command in docker go node npm ss setsid;do command -v "$command" >/dev/null || { echo "缺少 $command" >&2;return 1; };done
  ensure_env dev
  export DB_HOST=127.0.0.1 APP_PUBLIC_URL=http://localhost:5173 WORKER_HEARTBEAT_FILE="$state_dir/worker-heartbeat.json"
  if [[ -z "${LOCAL_STORAGE_DIR:-}" || "$LOCAL_STORAGE_DIR" == /data ]];then export LOCAL_STORAGE_DIR="$state_dir/files";fi
  if port_in_use 5173 && ! owned_process frontend;then echo '5173 已被其他服务占用。' >&2;return 1;fi
  start_database
  if [[ "$action" == restart ]];then stop_process frontend;stop_process worker;stop_process server;fi
  if owned_process server && owned_process worker;then echo '后端已运行；更新代码或配置请使用 dev restart。'
  else
   stop_process worker;stop_process server
   if port_in_use 8080;then echo '8080 已被其他服务占用。' >&2;return 1;fi
   (cd "$repo_dir/backend" && "${frontend_env[@]}" CGO_ENABLED=0 go build -tags=nomsgpack -trimpath -o "$state_dir/poncis" ./cmd)
   "${runtime_env[@]}" "$state_dir/poncis" storage check
   nohup "${server_env[@]}" "$state_dir/poncis" server --listen 127.0.0.1:8080 > "$state_dir/server.log" 2>&1 </dev/null &
   echo "$!" > "$state_dir/server.pid"
   wait_process server
   nohup "${runtime_env[@]}" "$state_dir/poncis" worker > "$state_dir/worker.log" 2>&1 </dev/null &
   echo "$!" > "$state_dir/worker.pid"
  fi
  wait_process server;wait_process worker
  if ! port_in_use 5173;then
   (
    cd "$repo_dir/frontend";frontend_install
    nohup "${frontend_env[@]}" PONCIS_BACKEND_URL=http://127.0.0.1:8080 PONCIS_PUBLIC_URL="$APP_PUBLIC_URL" \
     setsid node "$repo_dir/frontend/node_modules/vite/bin/vite.js" --host 127.0.0.1 > "$state_dir/frontend.log" 2>&1 </dev/null &
    echo "$!" > "$state_dir/frontend.pid"
   )
   for ((attempt=0;attempt<30;attempt++));do
    if ! owned_process frontend;then
     # nohup/env may still be executing before the child reports the Vite command.
     local frontend_pid
     frontend_pid="$(cat "$state_dir/frontend.pid" 2>/dev/null || true)"
     if [[ ! "$frontend_pid" =~ ^[0-9]+$ ]] || ! kill -0 "$frontend_pid" 2>/dev/null;then
      echo '前端已退出，请查看 frontend.log。' >&2;return 1
     fi
    fi
    if owned_process frontend && port_in_use 5173;then break;fi
    sleep 1
   done
   if ! port_in_use 5173;then echo '前端尚未就绪，请查看 frontend.log。' >&2;return 1;fi
  fi
  echo "开发入口：http://localhost:5173；配置：$env_file"
  ;;
 down)
  stop_process frontend;stop_process worker;stop_process server
  if docker container inspect "$db_container" >/dev/null 2>&1;then check_container;docker stop "$db_container" >/dev/null;fi
  echo '服务已停止，数据和配置保留。';;
 status)
  for name in server worker frontend;do if owned_process "$name";then echo "$name：运行中";else echo "$name：未由此脚本运行";fi;done
  if docker container inspect "$db_container" >/dev/null 2>&1;then check_container;docker inspect --format 'postgres：{{.State.Status}}' "$db_container";fi;;
 *) echo '用法：bash deploy/run.sh dev up|restart|down|status' >&2;return 1;;
 esac
}
main(){
 case "${1:-}" in
 dev) shift;dev "$@";;
 prod) shift;source "$deploy_dir/production.sh";production "$@";;
 compose) shift;load_env;compose "$@";;
 up)
  shift;docker compose version >/dev/null;ensure_env product;compose config --quiet
  (umask 022;cd "$repo_dir/frontend";frontend_install;"${frontend_env[@]}" npm run build)
  compose up -d --build --wait --wait-timeout 180 "$@";;
 *) echo '用法：bash deploy/run.sh dev up|restart|down|status，或 up，或 compose ...，或 prod check|apply|rollback|status' >&2;return 1;;
 esac
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]];then main "$@";fi
