#!/usr/bin/env bash
set -euo pipefail
umask 077
deploy_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
repo_dir="$(dirname -- "$deploy_dir")"
state_dir="${XDG_DATA_HOME:-$HOME/.local/share}/poncis"
db_container=poncis-wsl-dev-db
db_volume=poncis_wsl_dev_pg
redis_container=poncis-wsl-dev-redis
redis_image=redis:8.2-alpine@sha256:b51665e66f00759be7c3152ad5ac3c66fb2f619c13ef62dea7cc1f9914524635
# Only the HTTP startup receives initializer credentials; its runtime uses a separate pool.
server_env=(env -u PG_ADMIN_PASSWORD -u PONCIS_USER_PASSWORD)
runtime_env=("${server_env[@]}" -u DB_INIT_USER -u DB_INIT_PASSWORD)
frontend_env=("${runtime_env[@]}" -u DEBUG -u DB_PASSWORD -u REDIS_PASSWORD -u SESSION_SECRET -u LLM_API_KEY
 -u OSS_ACCESS_KEY_ID -u OSS_ACCESS_KEY_SECRET -u OSS_SECURITY_TOKEN -u CDN_URL_KEY_A)

load_env(){
 env_file="$1"
 [[ -f "$env_file" ]] || { echo "Missing configuration file $env_file. Create it from backend/configs/.env.example and adjust it for your environment." >&2;return 1; }
 local line key value number=0
 local -A seen=()
 while IFS= read -r line || [[ -n "$line" ]];do
  number=$((number+1));line="${line%$'\r'}"
  [[ "$line" =~ ^[[:space:]]*(#.*)?$ ]] && continue
  if [[ ! "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]];then
   echo "Expected KEY=value on line $number of the configuration file." >&2;return 1
  fi
  key="${BASH_REMATCH[1]}";value="${BASH_REMATCH[2]}"
  if [[ -v "seen[$key]" ]];then echo "Duplicate setting $key on line $number of the configuration file." >&2;return 1;fi
  seen[$key]=1
  if [[ ${#value} -ge 2 && ( "$value" == \"*\" || "$value" == \'*\' ) ]];then value="${value:1:${#value}-2}";fi
  export "$key=$value"
 done < "$env_file"
}
fixed_config(){
 local key="$1" expected="$2"
 if [[ -v "$key" && "${!key}" != "$expected" ]];then
  echo "This deployment requires $key to be set to $expected." >&2;return 1
 fi
 export "$key=$expected"
}
memory_mb_bytes(){
 local value="$1"
 [[ "$value" =~ ^[1-9][0-9]{0,12}$ && "$value" -le 8796093022207 ]] || return 1
 printf '%s' "$((value * 1048576))"
}
positive_seconds(){
 local value="$1"
 [[ "$value" =~ ^[1-9][0-9]{0,9}$ && "$value" -le 9223372036 ]]
}
memory_config(){
 local entry key fallback
 for entry in "$@";do
  key="${entry%:*}";fallback="${entry#*:}"
  if [[ ! -v "$key" ]];then export "$key=$fallback";fi
  memory_mb_bytes "${!key}" >/dev/null || { echo "Set $key to a positive whole number of MB within the supported range. Omit the unit." >&2;return 1; }
 done
}
resource_config(){
 if [[ -v UPLOAD_MAX_BYTES ]];then echo 'UPLOAD_MAX_BYTES is no longer supported. Set UPLOAD_MAX_MB to a whole number of MB without a unit.' >&2;return 1;fi
 export PG_MAX_CONNECTIONS="${PG_MAX_CONNECTIONS-128}"
 [[ "$PG_MAX_CONNECTIONS" =~ ^[1-9][0-9]{0,5}$ && "$PG_MAX_CONNECTIONS" -le 262143 ]] || {
  echo 'PG_MAX_CONNECTIONS must be an integer from 1 to 262143.' >&2;return 1;
 }
 memory_config REDIS_MAX_MEMORY:128 UPLOAD_MAX_MB:32 || return
 local entry key fallback
 for entry in TASK_RESULT_TTL:600 LLM_REQUEST_TIMEOUT:5 STORAGE_REQUEST_TIMEOUT:5 STORAGE_URL_TTL_SECONDS:900;do
  key="${entry%:*}";fallback="${entry#*:}"
  if [[ ! -v "$key" ]];then export "$key=$fallback";fi
  positive_seconds "${!key}" || { echo "Set $key to a positive whole number of seconds within the supported range. Omit the unit." >&2;return 1; }
 done
}
dev_config(){
 resource_config || return
 memory_config PG_MEMORY_LIMIT:192 PG_MEMORY_SWAP_LIMIT:384 REDIS_MEMORY_LIMIT:256 || return
 (( REDIS_MAX_MEMORY < REDIS_MEMORY_LIMIT )) || { echo 'Keep REDIS_MAX_MEMORY below REDIS_MEMORY_LIMIT to allow for Redis overhead.' >&2;return 1; }
 (( PG_MEMORY_SWAP_LIMIT >= PG_MEMORY_LIMIT )) || { echo 'PG_MEMORY_SWAP_LIMIT must be at least PG_MEMORY_LIMIT.' >&2;return 1; }
 fixed_config DB_HOST 127.0.0.1 || return
 export REDIS_ADDRESS="${REDIS_ADDRESS-127.0.0.1:56379}"
 [[ "$REDIS_ADDRESS" =~ ^127\.0\.0\.1:([1-9][0-9]{0,4})$ && "${BASH_REMATCH[1]}" -le 65535 ]] || {
  echo 'Set REDIS_ADDRESS to 127.0.0.1 followed by a colon and a valid port.' >&2;return 1;
 }
 redis_port="${REDIS_ADDRESS##*:}"
 fixed_config REDIS_PASSWORD '' || return
 fixed_config AUTOMATION_CONFIG_DIR "$repo_dir/backend/configs/automation" || return
 fixed_config WORKER_HEARTBEAT_FILE "$state_dir/worker-heartbeat.json" || return
 redis_image="${REDIS_IMAGE-$redis_image}"
 export APP_PUBLIC_URL="${APP_PUBLIC_URL-http://localhost:5173}"
 case "$APP_PUBLIC_URL" in http://localhost:5173|http://127.0.0.1:5173) ;;*) echo 'In WSL, set APP_PUBLIC_URL to http://localhost:5173 or http://127.0.0.1:5173.' >&2;return 1;;esac
 fixed_config PONCIS_BACKEND_URL http://127.0.0.1:8080 || return
 fixed_config PONCIS_PUBLIC_URL "$APP_PUBLIC_URL" || return
 if [[ ! -v LOCAL_STORAGE_DIR ]];then export LOCAL_STORAGE_DIR="$state_dir/files";fi
 [[ "$LOCAL_STORAGE_DIR" == /* ]] || { echo 'In WSL, LOCAL_STORAGE_DIR must be an absolute path.' >&2;return 1; }
}
production_config(){
 resource_config || return
 memory_config PONCIS_MEMORY_LIMIT:512 PONCIS_SWAP_LIMIT:2048 || return
 export PONCIS_CPU_LIMIT="${PONCIS_CPU_LIMIT-1.5}"
 [[ "$PONCIS_CPU_LIMIT" =~ ^[0-9]{1,4}(\.[0-9]{1,2})?$ ]] &&
  LC_ALL=C awk -v cpu="$PONCIS_CPU_LIMIT" 'BEGIN {exit !(cpu > 0)}' || {
  echo 'Set PONCIS_CPU_LIMIT to a positive number of CPU cores with up to two decimal places. Omit the unit.' >&2;return 1;
 }
 (( REDIS_MAX_MEMORY < PONCIS_MEMORY_LIMIT )) || { echo 'REDIS_MAX_MEMORY must be lower than PONCIS_MEMORY_LIMIT.' >&2;return 1; }
 local key
 for key in PG_MEMORY_LIMIT PG_MEMORY_SWAP_LIMIT REDIS_MEMORY_LIMIT SERVER_MEMORY_LIMIT WORKER_MEMORY_LIMIT NGINX_MEMORY_LIMIT;do
  if [[ -v "$key" ]];then echo "Production no longer supports $key. Use PONCIS_MEMORY_LIMIT and PONCIS_SWAP_LIMIT." >&2;return 1;fi
 done
 fixed_config DB_HOST postgres || return
 fixed_config DB_PORT 5432 || return
 fixed_config DB_SCHEMA app || return
 fixed_config DB_SSLMODE disable || return
 fixed_config REDIS_ADDRESS redis:6379 || return
 fixed_config LOCAL_STORAGE_DIR /data || return
 local label='[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?'
 [[ "${APP_PUBLIC_URL-}" =~ ^https://${label}(\.${label})*$ && ${#APP_PUBLIC_URL} -le 261 ]] || {
  echo 'In production, set APP_PUBLIC_URL to https:// followed by the site domain.' >&2;return 1
 }
 fixed_config WORKER_HEARTBEAT_FILE /tmp/worker-heartbeat.json || return
 fixed_config PONCIS_SHARED_DIR /opt/poncis/shared || return
 fixed_config AUTOMATION_CONFIG_DIR /configs/automation || return
}
production_resources(){
 [[ "$(docker info --format '{{.CgroupDriver}} {{.CgroupVersion}}')" == 'systemd 2' ]] || {
  echo 'Production resource limits require Docker to use the systemd cgroup driver and cgroup v2.' >&2;return 1;
 }
 local quota
 quota="$(LC_ALL=C awk -v cpu="$PONCIS_CPU_LIMIT" -v total="$(nproc)" 'BEGIN {if(cpu > total) exit 1; printf "%.0f%%", cpu * 100}')" || {
  echo 'PONCIS_CPU_LIMIT exceeds the number of CPU cores available on this host.' >&2;return 1;
 }
 if ! cmp -s "$deploy_dir/poncis.slice" /etc/systemd/system/poncis.slice;then
  install -m 644 "$deploy_dir/poncis.slice" /etc/systemd/system/poncis.slice
  systemctl daemon-reload
 fi
 # Persistent properties survive reboot; MemorySwapMax is additional swap.
 systemctl set-property poncis.slice "CPUQuota=$quota" \
  "MemoryMax=$(memory_mb_bytes "$PONCIS_MEMORY_LIMIT")" "MemorySwapMax=$(memory_mb_bytes "$PONCIS_SWAP_LIMIT")"
 systemctl start poncis.slice
}
frontend_install(){
 if [[ ! -d node_modules || package-lock.json -nt node_modules/.package-lock.json ]];then
  "${frontend_env[@]}" npm ci --no-audit --no-fund
 fi
}
process_start(){
 local stat
 stat="$(cat "/proc/$1/stat" 2>/dev/null)" || return 1
 stat="${stat##*) }"
 local fields=();read -ra fields <<< "$stat"
 [[ ${#fields[@]} -ge 20 ]] || return 1
 printf '%s' "${fields[19]}"
}
process_identity_matches(){
 local pid="$1" started="$2" boot="$3"
 [[ "$pid" =~ ^[0-9]+$ && "$started" =~ ^[0-9]+$ ]] || return 1
 [[ "$boot" == "$(cat /proc/sys/kernel/random/boot_id)" && "$started" == "$(process_start "$pid")" ]]
}
process_matches(){
 local name="$1" pid="$2" started="$3" boot="$4" executable
 process_identity_matches "$pid" "$started" "$boot" || return 1
 local args=();mapfile -d '' -t args 2>/dev/null < "/proc/$pid/cmdline" || return 1
 if [[ "$name" == frontend ]];then
  [[ "$(readlink "/proc/$pid/cwd")" == "$repo_dir/frontend" && "${args[1]:-}" == "$repo_dir/frontend/node_modules/vite/bin/vite.js" ]]
 else
  executable="$(readlink "/proc/$pid/exe")"
  [[ ( "$executable" == "$state_dir/poncis" || "$executable" == "$state_dir/poncis (deleted)" ) && "${args[1]:-}" == "$name" ]]
 fi
}
owned_process(){
 local name="$1" pid started boot role extra
 [[ -f "$state_dir/$name.pid" ]] || return 1
 read -r pid started boot role extra < "$state_dir/$name.pid" || return 1
 [[ "$role" == "$name" && -z "$extra" ]] || return 1
 process_matches "$name" "$pid" "$started" "$boot"
}
record_process(){
 local name="$1" pid="$2" started="$3" boot="$4" temp attempt status
 for ((attempt=0;attempt<50;attempt++));do
  if process_matches "$name" "$pid" "$started" "$boot";then
   temp="$(mktemp "$state_dir/$name.pid.XXXXXX")"
   printf '%s %s %s %s\n' "$pid" "$started" "$boot" "$name" > "$temp" || { status=$?;rm -f -- "$temp";return "$status"; }
   mv -f -- "$temp" "$state_dir/$name.pid" || { status=$?;rm -f -- "$temp";return "$status"; }
   return
  fi
  sleep 0.1
 done
 echo "$name failed to start. View logs with journalctl -t poncis-wsl-dev-$name -n 80 --no-pager" >&2;return 1
}
start_process(){
 local name="$1" directory="$2" pid started boot;shift 2
 boot="$(cat /proc/sys/kernel/random/boot_id)"
 # systemd-cat execs the command, so the recorded PID still belongs to Go/Node.
 (cd "$directory";exec nohup systemd-cat --identifier="poncis-wsl-dev-$name" --level-prefix=false "$@") >/dev/null 2>&1 </dev/null 9>&- &
 pid="$!";started="$(process_start "$pid")" || return 1
 started_processes+=("$name $pid $started $boot")
 record_process "$name" "$pid" "$started" "$boot"
}
stop_process_instance(){
 local name="$1" pid="$2" started="$3" boot="$4" attempt
 local matches=(process_matches "$name" "$pid" "$started" "$boot")
 # Only rollback supplies this mode for a PID captured by this startup. The
 # journal wrapper may still be preparing exec when registration times out.
 if [[ "${5:-}" == starting ]];then matches=(process_identity_matches "$pid" "$started" "$boot");fi
 "${matches[@]}" || return 0
 kill -TERM "$pid" || { "${matches[@]}" && return 1;return 0; }
 for ((attempt=0;attempt<120;attempt++));do
  "${matches[@]}" || return 0
  sleep 1
 done
 echo "$name is still shutting down. Try again shortly." >&2;return 1
}
rollback_started_processes(){
 local status="$?" index name pid started boot record
 trap - EXIT
 if ((status != 0));then
  # Cleanup must preserve the startup failure, even when a process cannot drain.
  set +e
  for ((index=${#started_processes[@]}-1;index>=0;index--));do
   read -r name pid started boot <<< "${started_processes[index]}"
   stop_process_instance "$name" "$pid" "$started" "$boot" starting
   record="$pid $started $boot $name"
   if [[ -f "$state_dir/$name.pid" && "$(cat "$state_dir/$name.pid")" == "$record" ]] && ! process_identity_matches "$pid" "$started" "$boot";then
    rm -f -- "$state_dir/$name.pid"
   fi
  done
 fi
 exit "$status"
}
stop_process(){
 local name="$1" pid started boot role record
 if owned_process "$name";then
  record="$(cat "$state_dir/$name.pid")"
  read -r pid started boot role <<< "$record"
  process_matches "$name" "$pid" "$started" "$boot" || return 1
  stop_process_instance "$name" "$pid" "$started" "$boot"
  [[ "$(cat "$state_dir/$name.pid")" == "$record" ]] || return 1
 fi
 rm -f -- "$state_dir/$name.pid"
}
port_in_use(){ ss -ltnH "sport = :$1" | grep -q .; }
check_container(){
 [[ "$(docker inspect --format '{{index .Config.Labels "poncis.mode"}}' "$db_container")" == wsl-development ]] || {
  echo 'A container with this name belongs to another environment. No changes made.' >&2;return 1;
 }
}
journal_container_configured(){
 [[ "$(docker inspect --format '{{.HostConfig.LogConfig.Type}}|{{index .HostConfig.LogConfig.Config "tag"}}' "$1")" == 'journald|{{.Name}}' ]]
}
start_database(){
 local attempt limit swap expected_command
 limit="$(memory_mb_bytes "$PG_MEMORY_LIMIT")";swap="$(memory_mb_bytes "$PG_MEMORY_SWAP_LIMIT")"
 expected_command="[\"postgres\",\"-c\",\"max_connections=$PG_MAX_CONNECTIONS\",\"-c\",\"shared_buffers=16MB\"]"
 if docker container inspect "$db_container" >/dev/null 2>&1;then
  check_container
  if [[ "$(docker inspect --format '{{range (index .HostConfig.PortBindings "5432/tcp")}}{{.HostIp}}:{{.HostPort}}{{end}}' "$db_container")" != "127.0.0.1:$DB_PORT" ]];then
   echo 'DB_PORT does not match the existing WSL database. Correct dev.env and try again. The database is unchanged.' >&2;return 1
  fi
  if [[ "$(docker inspect --format '{{json .Config.Cmd}}' "$db_container")" != "$expected_command" ||
        "$(docker inspect --format '{{.HostConfig.Memory}}' "$db_container")" != "$limit" ||
        "$(docker inspect --format '{{.HostConfig.MemorySwap}}' "$db_container")" != "$swap" ||
        "$(docker inspect --format '{{.HostConfig.NanoCpus}}' "$db_container")" != 400000000 ||
        "$(docker inspect --format '{{.HostConfig.ShmSize}}' "$db_container")" != 33554432 ||
        "$(docker inspect --format '{{.Config.Image}}' "$db_container")" != "${POSTGRES_IMAGE-pgvector/pgvector:pg16}" ]] || ! journal_container_configured "$db_container";then
   if owned_process server || owned_process worker;then echo 'The database configuration has changed. Run dev restart to apply it. The running instance is unchanged.' >&2;return 1;fi
   [[ "$(docker inspect --format '{{range .Mounts}}{{if eq .Destination "/var/lib/postgresql/data"}}{{.Name}}{{end}}{{end}}' "$db_container")" == "$db_volume" ]] || {
    echo 'The database volume does not match. The container configuration is unchanged.' >&2;return 1;
   }
   docker stop --time 60 "$db_container" >/dev/null
   docker rm "$db_container" >/dev/null
  fi
 fi
 if docker container inspect "$db_container" >/dev/null 2>&1;then
  docker start "$db_container" >/dev/null
 else
  if port_in_use "$DB_PORT";then echo "Database port $DB_PORT is already in use." >&2;return 1;fi
  if docker volume inspect "$db_volume" >/dev/null 2>&1;then
   [[ "$(docker volume inspect --format '{{index .Labels "poncis.mode"}}' "$db_volume")" == wsl-development ]] || {
    echo 'A volume with this name belongs to another environment. No changes made.' >&2;return 1;
   }
  else docker volume create --label poncis.mode=wsl-development "$db_volume" >/dev/null;fi
  local pg_env result=0
  pg_env="$(mktemp /tmp/poncis-postgres.XXXXXX)"
  printf 'POSTGRES_DB=%s\nPOSTGRES_USER=postgres\nPOSTGRES_PASSWORD=%s\nAPP_DB_USER=%s\nAPP_DB_PASSWORD=%s\nDB_INIT_USER=%s\nDB_INIT_PASSWORD=%s\n' \
   "$DB_NAME" "$PG_ADMIN_PASSWORD" "$DB_USER" "$DB_PASSWORD" "$DB_INIT_USER" "$DB_INIT_PASSWORD" > "$pg_env"
  docker run --detach --name "$db_container" --label poncis.mode=wsl-development --restart unless-stopped \
   --log-driver journald --log-opt 'tag={{.Name}}' \
   --memory "$limit" --memory-swap "$swap" --cpus 0.40 --shm-size 32m \
   --env-file "$pg_env" -v "$db_volume:/var/lib/postgresql/data" \
   -v "$deploy_dir/postgres-bootstrap.sh:/docker-entrypoint-initdb.d/001-bootstrap.sh:ro" \
   -p "127.0.0.1:$DB_PORT:5432" "${POSTGRES_IMAGE-pgvector/pgvector:pg16}" \
   postgres -c "max_connections=$PG_MAX_CONNECTIONS" -c shared_buffers=16MB >/dev/null || result=$?
  rm -f -- "$pg_env";[[ "$result" == 0 ]] || return "$result"
 fi
 for ((attempt=0;attempt<60;attempt++));do
  if docker exec "$db_container" sh -c 'test -f /var/lib/postgresql/data/.bootstrap-complete && pg_isready -q -h 127.0.0.1 -U postgres -d "$POSTGRES_DB"';then return;fi
  sleep 1
 done
 echo "The database is not ready. View logs with docker logs $db_container" >&2;return 1
}
start_redis(){
 local attempt maximum limit expected_command
 maximum="$(memory_mb_bytes "$REDIS_MAX_MEMORY")";limit="$(memory_mb_bytes "$REDIS_MEMORY_LIMIT")"
 expected_command="[\"--save\",\"\",\"--appendonly\",\"no\",\"--maxmemory\",\"$maximum\",\"--maxmemory-policy\",\"noeviction\",\"--protected-mode\",\"no\"]"
 if docker container inspect "$redis_container" >/dev/null 2>&1;then
  [[ "$(docker inspect --format '{{index .Config.Labels "poncis.mode"}}' "$redis_container")" == wsl-development ]] || { echo 'The existing Redis container does not belong to this development environment.' >&2;return 1; }
  [[ "$(docker inspect --format '{{range (index .HostConfig.PortBindings "6379/tcp")}}{{.HostIp}}:{{.HostPort}}{{end}}' "$redis_container")" == "$REDIS_ADDRESS" ]] || { echo 'The development Redis port binding does not match REDIS_ADDRESS.' >&2;return 1; }
  if [[ "$(docker inspect --format '{{json .Config.Cmd}}' "$redis_container")" != "$expected_command" ||
        "$(docker inspect --format '{{.HostConfig.Memory}}' "$redis_container")" != "$limit" ||
        "$(docker inspect --format '{{.HostConfig.MemorySwap}}' "$redis_container")" != "$limit" ||
        "$(docker inspect --format '{{.Config.Image}}' "$redis_container")" != "$redis_image" ]] || ! journal_container_configured "$redis_container";then
   if owned_process server || owned_process worker;then echo 'The Redis configuration has changed. Run dev restart to apply it. The running instance is unchanged.' >&2;return 1;fi
   docker stop --time 10 "$redis_container" >/dev/null
   docker rm "$redis_container" >/dev/null
  fi
 fi
 if docker container inspect "$redis_container" >/dev/null 2>&1;then
  docker start "$redis_container" >/dev/null
 else
  if port_in_use "$redis_port";then echo "The Redis port is already in use." >&2;return 1;fi
  docker run -d --name "$redis_container" --label poncis.mode=wsl-development --restart unless-stopped \
   --log-driver journald --log-opt 'tag={{.Name}}' \
   --memory "$limit" --memory-swap "$limit" --pids-limit 32 --read-only --cap-drop ALL --security-opt no-new-privileges \
   --entrypoint redis-server --user redis --tmpfs /data:rw,nosuid,nodev,noexec,size=1m -p "$REDIS_ADDRESS:6379" \
   "$redis_image" --save '' --appendonly no --maxmemory "$maximum" --maxmemory-policy noeviction --protected-mode no >/dev/null
 fi
 for ((attempt=0;attempt<30;attempt++));do
  if docker exec "$redis_container" redis-cli ping 2>/dev/null | grep -qx PONG;then return;fi
  sleep 1
 done
 echo 'Redis is not ready.' >&2;return 1
}
wait_process(){
 local name="$1" attempt options=()
 [[ "$name" != worker ]] || options=(--pid-file "$state_dir/worker.pid")
 for ((attempt=0;attempt<60;attempt++));do
  owned_process "$name" || { echo "$name exited. View logs with journalctl -t poncis-wsl-dev-$name -n 80 --no-pager" >&2;return 1; }
  if "${runtime_env[@]}" "$state_dir/poncis" healthcheck "$name" "${options[@]}" >/dev/null 2>&1;then return;fi
  sleep 1
 done
 echo "$name is not ready. View logs with journalctl -t poncis-wsl-dev-$name -n 80 --no-pager" >&2;return 1
}
dev(){
 local instance="${PONCIS_DEV_INSTANCE:-}"
 if [[ -n "$instance" ]];then
  [[ "$instance" =~ ^[a-z0-9][a-z0-9-]{0,30}$ ]] || { echo 'Use 1 to 31 lowercase letters, digits or hyphens for the local instance name. Start with a letter or digit.' >&2;return 1; }
  db_container+="-$instance"
  redis_container+="-$instance"
  db_volume+="-$instance"
  state_dir+="/instances/$instance"
 fi
 local action="${1:-up}" attempt
 mkdir -p "$state_dir";chmod 700 "$state_dir"
 case "$action" in up|restart|down) exec 9>"$state_dir/dev.lock";flock -n 9 || { echo 'Another operation is already starting or stopping the development environment.' >&2;return 1; };; esac
 case "$action" in
 up|restart)
  (
  local started_processes=()
  trap rollback_started_processes EXIT
  for command in docker go node npm ss setsid flock systemd-cat;do command -v "$command" >/dev/null || { echo "Required command not found: $command" >&2;return 1; };done
  [[ -S /run/systemd/journal/stdout ]] || { echo 'The system journal is unavailable. Start systemd-journald and try again.' >&2;return 1; }
  systemd-cat --identifier=poncis-wsl-dev-startup --level-prefix=false true || return
  load_env "$deploy_dir/env/dev.env"
  dev_config
  if port_in_use 5173 && ! owned_process frontend;then echo 'Port 5173 is already in use.' >&2;return 1;fi
  if [[ "$action" == restart ]];then stop_process frontend;stop_process worker;stop_process server;fi
  start_database
  start_redis
  if owned_process server && owned_process worker;then
   echo 'The backend is already running. Run dev restart to apply code or configuration changes.';wait_process server
  else
   stop_process worker;stop_process server
   if port_in_use 8080;then echo 'Port 8080 is already in use.' >&2;return 1;fi
   local version revision
   version="$(cat "$repo_dir/VERSION")"
   [[ "$version" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || { echo 'VERSION must contain a version in the form X.Y or X.Y.Z.' >&2;return 1; }
   revision="$(git -C "$repo_dir" rev-parse HEAD)"
   git -C "$repo_dir" diff --quiet HEAD || revision+='-dirty'
   (cd "$repo_dir/backend" && "${frontend_env[@]}" CGO_ENABLED=0 go build -tags=nomsgpack -trimpath \
    -ldflags "-X main.version=$version -X main.revision=$revision" -o "$state_dir/poncis" ./cmd)
   "${runtime_env[@]}" "$state_dir/poncis" storage check
   start_process server "$repo_dir" "${server_env[@]}" "$state_dir/poncis" server --listen 127.0.0.1:8080
   wait_process server
   start_process worker "$repo_dir" "${runtime_env[@]}" "$state_dir/poncis" worker
  fi
  wait_process worker
  if ! port_in_use 5173;then
   (cd "$repo_dir/frontend";frontend_install)
   start_process frontend "$repo_dir/frontend" "${frontend_env[@]}" PONCIS_BACKEND_URL=http://127.0.0.1:8080 PONCIS_PUBLIC_URL="$APP_PUBLIC_URL" \
    setsid node "$repo_dir/frontend/node_modules/vite/bin/vite.js" --host 127.0.0.1
   for ((attempt=0;attempt<30;attempt++));do
    owned_process frontend || { echo 'The frontend exited. View logs with journalctl -t poncis-wsl-dev-frontend -n 80 --no-pager' >&2;return 1; }
    if owned_process frontend && port_in_use 5173;then break;fi
    sleep 1
   done
   if ! port_in_use 5173;then echo 'The frontend is not ready. View logs with journalctl -t poncis-wsl-dev-frontend -n 80 --no-pager' >&2;return 1;fi
  fi
  echo "Development URL: $APP_PUBLIC_URL  Configuration: $env_file"
  )
  ;;
 down)
  stop_process frontend;stop_process worker;stop_process server
  if docker container inspect "$db_container" >/dev/null 2>&1;then check_container;docker stop "$db_container" >/dev/null;fi
  if docker container inspect "$redis_container" >/dev/null 2>&1;then
   [[ "$(docker inspect --format '{{index .Config.Labels "poncis.mode"}}' "$redis_container")" == wsl-development ]] || return 1
   docker stop "$redis_container" >/dev/null
  fi
  echo 'Services stopped. Data and configuration are unchanged.';;
 status)
  for name in server worker frontend;do if owned_process "$name";then echo "$name: running";else echo "$name: not running under this script";fi;done
  if docker container inspect "$db_container" >/dev/null 2>&1;then check_container;docker inspect --format 'postgres: {{.State.Status}}' "$db_container";fi
  if docker container inspect "$redis_container" >/dev/null 2>&1;then docker inspect --format 'redis: {{.State.Status}}' "$redis_container";fi;;
 cli)
  shift;load_env "$deploy_dir/env/dev.env"
  dev_config
  env -u PG_ADMIN_PASSWORD -u DB_INIT_USER -u DB_INIT_PASSWORD "$state_dir/poncis" "$@";;
 *) echo 'Usage: bash deploy/run.sh dev up|restart|down|status|cli ...' >&2;return 1;;
 esac
}
prod_compose(){
 local -a files=(-f "$deploy_dir/compose.yaml")
 if [[ -f "$deploy_dir/compose.local.yaml" ]];then files+=(-f "$deploy_dir/compose.local.yaml");fi
 docker compose --project-name poncis-production --project-directory "$deploy_dir" \
  --env-file /dev/null "${files[@]}" "$@"
}
local_release(){
 [[ "$APP_IMAGE" =~ ^localhost/poncis/backend:[a-f0-9]{64}$ &&
    "$FRONTEND_IMAGE" =~ ^localhost/poncis/frontend:[a-f0-9]{64}$ ]]
}
prod_manifest(){
 # Keep trailing newlines for the size check and reject embedded NUL bytes.
 local manifest LC_ALL=C
 local -a lines
 manifest="$(timeout 15s head -c 2049 | tr '\000' '\001' && printf .)" || return
 manifest="${manifest%.}"
 [[ ${#manifest} -le 2048 ]] || { echo 'Release manifest exceeds 2048 bytes.' >&2;return 1; }
 mapfile -t lines <<< "${manifest%$'\n'}"
 [[ ${#lines[@]} == 3 && "${lines[0]}" =~ ^COMMIT=[a-f0-9]{40}$ &&
    "${lines[1]}" == APP_IMAGE=* && "${lines[2]}" == FRONTEND_IMAGE=* ]] || {
  echo 'Invalid release manifest fields.' >&2;return 1;
 }
 export COMMIT="${lines[0]#*=}" APP_IMAGE="${lines[1]#*=}" FRONTEND_IMAGE="${lines[2]#*=}"
 if local_release;then return 0;fi
 [[ -n "${PONCIS_IMAGE_NAMESPACE-}" &&
    "$APP_IMAGE" == "$PONCIS_IMAGE_NAMESPACE/backend@sha256:"* &&
    "${APP_IMAGE#"$PONCIS_IMAGE_NAMESPACE/backend@sha256:"}" =~ ^[a-f0-9]{64}$ &&
    "$FRONTEND_IMAGE" == "$PONCIS_IMAGE_NAMESPACE/frontend@sha256:"* &&
    "${FRONTEND_IMAGE#"$PONCIS_IMAGE_NAMESPACE/frontend@sha256:"}" =~ ^[a-f0-9]{64}$ ]] || {
  echo 'Specify both images by local ID or both by digest in the configured registry namespace.' >&2;return 1;
 }
}
record_release()(
 local target="$1" temp
 temp="$(mktemp "$target.XXXXXX")"
 trap 'rm -f -- "$temp"' EXIT
 printf 'COMMIT=%s\nAPP_IMAGE=%s\nFRONTEND_IMAGE=%s\n' "$COMMIT" "$APP_IMAGE" "$FRONTEND_IMAGE" > "$temp"
 mv -f -- "$temp" "$target"
)
prepare_release_images(){
 local -a services=(postgres redis)
 if ! local_release;then services+=(server nginx);fi
 prod_compose pull --policy missing "${services[@]}" || return
 check_release_images
}
check_release_images(){
 local image id version revision previous=''
 for image in "$APP_IMAGE" "$FRONTEND_IMAGE";do
  if local_release;then
   id="$(docker image inspect --format '{{.Id}}' "$image")" || return
   [[ "$id" == "sha256:${image##*:}" ]] || { echo 'Local image ID does not match the release manifest.' >&2;return 1; }
  fi
  revision="$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$image")" || return
  version="$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' "$image")" || return
  [[ "$revision" == "$COMMIT" && "$version" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]] || {
   echo 'Invalid image version or revision mismatch with the release manifest.' >&2;return 1;
  }
  [[ -z "$previous" || "$previous" == "$version" ]] || { echo 'Backend and frontend image versions do not match.' >&2;return 1; }
  previous="$version"
 done
 echo "Release version: $previous"
}
publish_automation_config(){
 local directory="$PONCIS_SHARED_DIR/automation" service staging
 mkdir -p "$directory"
 chmod 0755 "$directory"
 staging="$(mktemp -d "$directory/.release.XXXXXX")"
 for service in source-extraction translation term-extraction text-check;do
  if ! docker run --pull=never --rm --network none --read-only --entrypoint cat "$APP_IMAGE" \
   "/configs/automation/$service.yaml" > "$staging/$service.yaml";then
   rm -f -- "$staging/"*.yaml;rmdir "$staging";return 1
  fi
 done
 chmod 0644 "$staging/"*.yaml
 for service in source-extraction translation term-extraction text-check;do
  mv -f -- "$staging/$service.yaml" "$directory/$service.yaml"
 done
 rmdir "$staging"
}
production(){
 [[ "$EUID" == 0 && "$deploy_dir" == /opt/poncis/control ]] || {
  echo 'Run production commands as root using /opt/poncis/control/run.sh on the server.' >&2;return 1;
 }
 load_env /opt/poncis/shared/product.env
 production_config
 local action="${1:-status}"
 case "$action" in
 apply)
  [[ $# == 1 ]] || { echo 'Usage: prod apply < release.env' >&2;return 1; }
  prod_manifest
  exec 9>/opt/poncis/release.lock
  flock -n 9 || { echo 'Another release is already in progress.' >&2;return 1; }
  prod_compose config --quiet
  production_resources
  prepare_release_images
  publish_automation_config
  prod_compose run --pull never --rm --no-deps server storage check --timeout=30s
  prod_compose up --pull never -d --remove-orphans --wait --wait-timeout 180
  record_release /opt/poncis/active.env
  echo "Deployed Poncis at commit $COMMIT."
  ;;
 status|check|compose)
  prod_manifest < /opt/poncis/active.env
  case "$action" in
   status) prod_compose ps;;
   check) prod_compose config --quiet;;
   compose) shift;prod_compose "$@";;
  esac
  ;;
 *) echo 'Usage: prod apply < release.env or prod status|check|compose ...' >&2;return 1;;
 esac
}
main(){
 case "${1:-}" in
 dev) shift;dev "$@";;
 prod) shift;production "$@";;
 *) echo 'Usage: bash deploy/run.sh dev up|restart|down|status|cli ... or, on the server, bash /opt/poncis/control/run.sh prod apply|status|check|compose ...' >&2;return 1;;
 esac
}
if [[ "${BASH_SOURCE[0]}" == "$0" ]];then main "$@";fi
