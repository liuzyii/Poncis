#!/usr/bin/env bash
# Builds run on a disposable hosted runner. Keep the deployment identity out of Docker.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
phase=${1:?}
dir="$RUNNER_TEMP/site-release"
sha=${GITHUB_SHA:?}
[[ "$sha" =~ ^[0-9a-f]{40}$ ]]

build() {
 local service="$1" context="$2"; shift 2
 local name="localhost/poncis-build/$service:$sha"
 docker buildx build --pull --load --platform linux/amd64 --provenance=false --sbom=false \
   --label "org.opencontainers.image.revision=$sha" \
   --label "org.opencontainers.image.version=$version" \
   --build-arg "PONCIS_REVISION=$sha" "$@" -f "$service/Dockerfile" -t "$name" "$context"
 docker image inspect --format '{{.Id}}' "$name" > "$dir/$service.id"
}

case "$phase" in
 build)
  mkdir -m 700 "$dir"
  exec > "$dir/build.log" 2>&1
  version=$(cat VERSION)
  [[ "$version" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]
  build backend backend --build-arg "APP_VERSION=$version"
  build frontend . --build-arg "VITE_LOGIN_PREVIEWS=${SITE_PREVIEWS:-0}"
  docker save "$(cat "$dir/backend.id")" "$(cat "$dir/frontend.id")" | gzip -1 > "$dir/images.gz"
  sha256sum "$dir/images.gz" | cut -d' ' -f1 > "$dir/hash"
  ;;
 deliver)
  [[ -s "$dir/build.log" ]]
  trap 'rm -f -- "$dir/key" "$dir/hosts" "$dir/images.gz" "$dir/build.log" "$dir/log"' EXIT
  printf '%s\n' "${RELEASE_KEY:?}" > "$dir/key"
  printf '%s\n' "${RELEASE_HOST_KEY:?}" > "$dir/hosts"
  unset RELEASE_KEY RELEASE_HOST_KEY
  tail -c 2097152 "$dir/build.log" > "$dir/log"
  [[ "$GITHUB_RUN_ID" =~ ^[0-9]+$ ]]
  transfer() {
    ssh -F /dev/null -T -i "$dir/key" -o BatchMode=yes -o IdentitiesOnly=yes \
      -o StrictHostKeyChecking=yes -o "UserKnownHostsFile=$dir/hosts" \
      -o GlobalKnownHostsFile=/dev/null -o HostKeyAlias=receiver -o ConnectTimeout=20 \
      -o ServerAliveInterval=20 -o ServerAliveCountMax=6 -o ClearAllForwardings=yes \
      -o ForwardAgent=no "poncis-deploy@${RELEASE_HOST:?}"
  }
  if [[ "${BUILD_RESULT:-}" == success ]]; then
    [[ "$(gh api "repos/$GITHUB_REPOSITORY/commits/main" --jq .sha)" == "$sha" ]]
    {
      printf 'publish %s %s %s %s %s %s %s\n' "$sha" "$GITHUB_RUN_ID" "$(stat -c%s "$dir/log")" \
        "$(stat -c%s "$dir/images.gz")" "$(cat "$dir/hash")" "$(cat "$dir/backend.id")" "$(cat "$dir/frontend.id")"
      cat "$dir/log" "$dir/images.gz"
    } | transfer
  else
    { printf 'failure %s %s %s\n' "$sha" "$GITHUB_RUN_ID" "$(stat -c%s "$dir/log")"; cat "$dir/log"; } | transfer
    exit 1
  fi
  ;;
 *) exit 2 ;;
esac
