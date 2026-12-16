#!/usr/bin/env bash
# Run in WSL/Linux with Python 3 and systemd-journald. No database or Redis is used.
set -euo pipefail
umask 077
run_script="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/run.sh"
audit_root="$(mktemp -d /tmp/poncis-runtime-audit.XXXXXX)"
export audit_root run_script
cleanup(){
 set +e
 local file pid
 for file in "$audit_root"/pids/*;do
  [[ -f "$file" ]] || continue
  read -r pid < "$file"
  [[ "$pid" =~ ^[0-9]+$ ]] || continue
  if [[ "$(readlink "/proc/$pid/exe")" == "$audit_root/state/poncis" ]];then
   kill -TERM "$pid"
  fi
 done
 rm -rf -- "$audit_root"
}
trap cleanup EXIT
mkdir -p "$audit_root/state" "$audit_root/pids" "$audit_root/repo/backend" "$audit_root/repo/frontend" "$audit_root/bin"
printf '0.17\n' > "$audit_root/repo/VERSION"
cp -L "$(command -v python3)" "$audit_root/state/poncis"
cat > "$audit_root/repo/server" <<'PY'
import os, time
with open(os.environ['audit_root'] + '/pids/' + os.path.basename(__file__), 'w') as output:
    output.write(str(os.getpid()) + '\n')
time.sleep(300)
PY
cp "$audit_root/repo/server" "$audit_root/repo/worker"
printf 'pass\n' > "$audit_root/storage"
printf '#!/bin/sh\nexit 0\n' > "$audit_root/bin/go"
printf '#!/bin/sh\nif [ "$3" = rev-parse ];then printf "%%040d\\n" 0;fi\n' > "$audit_root/bin/git"
chmod 700 "$audit_root/bin/go" "$audit_root/bin/git"
cat > "$audit_root/fixture.sh" <<'BASH'
source "$run_script"
state_dir="$audit_root/state";repo_dir="$audit_root/repo"
export PATH="$audit_root/bin:$PATH"
server_env=(env);runtime_env=(env);frontend_env=(env)
load_env(){ env_file=diagnostic; }
dev_config(){ APP_PUBLIC_URL=http://diagnostic.invalid; }
start_database(){ printf 'database-start\n' >> "$audit_root/dependencies"; }
start_redis(){ printf 'redis-start\n' >> "$audit_root/dependencies"; }
port_in_use(){ return 1; }
wait_process(){ [[ "$1" != worker || "$scenario" != fail-worker ]] || return 37; }
frontend_install(){ return 38; }
cd "$audit_root"
case "$scenario" in
 fail-worker|fail-frontend) dev up;;
 launch-server|launch-worker)
  started_processes=();trap rollback_started_processes EXIT
  exec 9>"$state_dir/dev.lock";flock -n 9
  role="${scenario#launch-}"
  start_process "$role" "$repo_dir" "$state_dir/poncis" "$role"
  # A running child must not keep the management lock alive.
  exec 9>&-
  flock -n "$state_dir/dev.lock" true
  ;;
 pid-create-fail|pid-write-fail|pid-move-fail)
  started_processes=();trap rollback_started_processes EXIT
  case "$scenario" in
   pid-create-fail) mktemp(){ return 41; };;
   pid-write-fail)
    printf(){
     if [[ "$1" == '%s %s %s %s\n' ]];then builtin printf 'partial';return 42;fi
     builtin printf "$@"
    };;
   pid-move-fail) mv(){ return 43; };;
  esac
  start_process server "$repo_dir" "$state_dir/poncis" server
  ;;
 delayed-exec)
  started_processes=();trap rollback_started_processes EXIT
  export AUDIT_SYSTEMD_CAT="$(command -v systemd-cat)"
  mkdir -p "$audit_root/delayed-bin"
  cat > "$audit_root/delayed-bin/systemd-cat" <<'SH'
#!/bin/sh
sleep 7
exec "$AUDIT_SYSTEMD_CAT" "$@"
SH
  chmod 700 "$audit_root/delayed-bin/systemd-cat"
  export PATH="$audit_root/delayed-bin:$PATH"
  start_process server "$repo_dir" "$state_dir/poncis" server
  ;;
 mismatched-identity)
  started_processes=();trap rollback_started_processes EXIT
  read -r pid started boot role < "$state_dir/server.pid"
  started_processes+=("server $pid 0 $boot")
  exit 44
  ;;
 *) exit 99;;
esac
BASH
run_case(){
 local scenario="$1" expected="$2" status
 # Do not call dev/start_process in an if condition: that disables errexit in Bash.
 set +e
 scenario="$scenario" bash "$audit_root/fixture.sh"
 status=$?
 set -e
 [[ "$status" == "$expected" ]] || { echo "$scenario returned $status instead of $expected" >&2;exit 1; }
}
assert_stopped(){
 local role="$1" pid
 [[ ! -f "$audit_root/state/$role.pid" ]] || { echo "stale $role record" >&2;exit 1; }
 if [[ -f "$audit_root/pids/$role" ]];then
  read -r pid < "$audit_root/pids/$role"
  [[ "$(readlink "/proc/$pid/exe" 2>/dev/null || true)" != "$audit_root/state/poncis" ]] || { echo "$role left running" >&2;exit 1; }
 fi
 [[ -z "$(find "$audit_root/state" -name '*.pid.*' -print -quit)" ]]
}
run_case fail-worker 37
assert_stopped server;assert_stopped worker
run_case fail-frontend 38
assert_stopped server;assert_stopped worker
run_case pid-create-fail 41
assert_stopped server
run_case pid-write-fail 42
assert_stopped server
run_case pid-move-fail 43
assert_stopped server
run_case delayed-exec 1
assert_stopped server
# Check again after the delayed wrapper would have execed the real service.
sleep 3
assert_stopped server
run_case launch-server 0
run_case launch-worker 0
run_case fail-frontend 38
source "$run_script"
state_dir="$audit_root/state";repo_dir="$audit_root/repo"
owned_process server;owned_process worker
run_case mismatched-identity 44
owned_process server
stop_process worker;stop_process server
[[ "$(wc -l < "$audit_root/dependencies")" == 6 ]]
printf 'Startup rollback, existing processes, PID failures, identity and lock checks passed.\n'

export COMMIT=diagnostic APP_IMAGE=backend-diagnostic FRONTEND_IMAGE=frontend-diagnostic
release="$audit_root/active.env"
previous=$'COMMIT=old\nAPP_IMAGE=old-backend\nFRONTEND_IMAGE=old-frontend'
printf '%s\n' "$previous" > "$release"
for fault in write move;do
 set +e
 (
  source "$run_script"
  if [[ "$fault" == write ]];then
   printf(){ if [[ "$1" == COMMIT=* ]];then builtin printf 'partial';return 45;fi;builtin printf "$@"; }
  else mv(){ return 46; }
  fi
  record_release "$release"
 )
 status=$?
 set -e
 [[ "$status" == 45 && "$fault" == write || "$status" == 46 && "$fault" == move ]]
 [[ "$(cat "$release")" == "$previous" ]]
 [[ -z "$(find "$audit_root" -maxdepth 1 -name 'active.env.*' -print -quit)" ]]
done
record_release "$release"
[[ "$(wc -l < "$release")" == 3 ]]
printf 'Atomic release manifest replacement and failure cleanup passed.\n'

# A failed image read must leave all currently active task configurations intact.
(
 source "$run_script"
 PONCIS_SHARED_DIR="$audit_root/shared"
 APP_IMAGE=backend-diagnostic
 config_version=old
 docker(){
  local source="${@: -1}"
  [[ "${fail_profile-}" != "$source" ]] || return 47
  printf 'profile: %s\nversion: %s\n' "$source" "$config_version"
 }
 publish_automation_config
 before="$(sha256sum "$PONCIS_SHARED_DIR/automation/"*.yaml)"
 config_version=new
 fail_profile=/configs/automation/term-extraction.yaml
 if publish_automation_config;then echo 'Failed task config read was ignored.' >&2;exit 1;fi
 [[ "$(sha256sum "$PONCIS_SHARED_DIR/automation/"*.yaml)" == "$before" ]]
 [[ -z "$(find "$PONCIS_SHARED_DIR/automation" -maxdepth 1 -name '.release.*' -print -quit)" ]]
)
printf 'Task configuration publication and failed-read isolation passed.\n'

# Exercise both delivery paths without talking to a registry or a Docker daemon.
(
 source "$run_script"
 commit=$(printf 'a%.0s' {1..40})
 backend=$(printf 'b%.0s' {1..64})
 frontend=$(printf 'c%.0s' {1..64})
 local_app="localhost/poncis/backend:$backend"
 local_web="localhost/poncis/frontend:$frontend"
 namespace=registry.example.org/team/app
 remote_app="$namespace/backend@sha256:$backend"
 remote_web="$namespace/frontend@sha256:$frontend"
 manifest(){ printf 'COMMIT=%s\nAPP_IMAGE=%s\nFRONTEND_IMAGE=%s\n' "$commit" "$1" "$2"; }
 reject(){
  if prod_manifest 2>/dev/null;then echo 'Invalid release manifest accepted.' >&2;exit 1;fi
 }
 prod_compose(){ printf '%s\n' "$*" > "$audit_root/pull"; }
 docker(){
  [[ "$1 $2 $3" == 'image inspect --format' ]] || return 1
  case "$4" in
   '{{.Id}}')
    if [[ "$5" == "$local_app" ]];then echo "sha256:$backend"
    elif [[ "$5" == "$local_web" ]];then echo "sha256:${web_id-$frontend}"
    else return 1;fi;;
   *revision*) echo "${image_commit-$commit}";;
   *version*) if [[ "$5" == "$FRONTEND_IMAGE" ]];then echo "${web_version-0.17}";else echo 0.17;fi;;
   *) return 1;;
  esac
 }
 unset PONCIS_IMAGE_NAMESPACE
 prod_manifest < <(manifest "$local_app" "$local_web")
 prepare_release_images
 [[ "$(cat "$audit_root/pull")" == 'pull --policy missing postgres redis' ]]
 if web_id="$backend" check_release_images 2>/dev/null;then echo 'Wrong image ID accepted.' >&2;exit 1;fi
 if web_version=0.18 check_release_images 2>/dev/null;then echo 'Version mismatch accepted.' >&2;exit 1;fi
 if image_commit=wrong check_release_images 2>/dev/null;then echo 'Revision mismatch accepted.' >&2;exit 1;fi
 PONCIS_IMAGE_NAMESPACE="$namespace"
 reject < <(manifest "$local_app" "$remote_web")
 reject < <(manifest "$remote_app" "$local_web")
 reject < <(manifest "$local_web" "$local_app")
 reject < <(manifest "${local_app%?}" "$local_web")
 reject < <(manifest "$local_app" "localhost/poncis/frontend:${frontend^^}")
 reject < <(manifest "$local_app" "$local_web=")
 reject < <(manifest "$local_app" "$local_web";printf '\0')
 reject < <(manifest "$local_app" "$local_web";echo)
 reject < <(manifest "$remote_app" "registry.example.org/other/frontend@sha256:$frontend")
 prod_manifest < <(manifest "$remote_app" "$remote_web")
 prepare_release_images
 [[ "$(cat "$audit_root/pull")" == 'pull --policy missing postgres redis server nginx' ]]
)
printf 'Local image IDs, label validation, pull isolation and remote rollback passed.\n'

(
 source "$run_script"
 deploy_dir="$audit_root/deploy"
 mkdir "$deploy_dir"
 docker(){ printf '%s\n' "$*"; }
 args="compose --project-name poncis-production --project-directory $deploy_dir --env-file /dev/null -f $deploy_dir/compose.yaml"
 [[ "$(prod_compose config --quiet)" == "$args config --quiet" ]]
 touch "$deploy_dir/compose.local.yaml"
 [[ "$(prod_compose config --quiet)" == "$args -f $deploy_dir/compose.local.yaml config --quiet" ]]
)
printf 'Optional production Compose override passed.\n'
