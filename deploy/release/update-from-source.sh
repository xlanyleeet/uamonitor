#!/usr/bin/env bash
# Builds the checked-out version on the server and updates an existing installation.
# Usage: bash update-from-source.sh [installation directory] [compose project]
set -euo pipefail
umask 077
source_dir="$(cd -- "$(dirname -- "$0")/../.." && pwd)"
target="$(cd -- "${1:-/opt/gradient-monitor}" && pwd)"
project="${2:-gradient-monitor}"
if [[ ! -f "$target/.env" || ! -f "$target/compose.yaml" ]]; then
  echo "No .env and compose.yaml in $target. Find the right directory with: docker compose ls" >&2
  exit 1
fi
compose() { docker compose --project-directory "$target" --env-file "$target/.env" -p "$project" "$@"; }
db="$(compose -f "$target/compose.yaml" ps -q db)"
if [[ -z "$db" ]]; then
  echo "The database of project $project is not running. Check the project name with: docker compose ls" >&2
  exit 1
fi
if [[ "$(docker inspect --format '{{index .Config.Labels "com.docker.compose.project"}}' "$db")" != "$project" ]]; then
  echo 'Compose project mismatch.' >&2
  exit 1
fi
stamp="$(date -u +%Y%m%d-%H%M%S)"
backup="$target/backups/$stamp"
mkdir -p -- "$backup"

# The site keeps running while the new images are built under a new tag.
docker build -t "gradient-monitor-api:$stamp" "$source_dir/backend-go"
docker build -t "gradient-monitor-web:$stamp" "$source_dir/frontend"
docker build -t "gradient-monitor-proxy:$stamp" -f "$source_dir/deploy/release/Dockerfile.proxy" "$source_dir/deploy/release"
docker tag "$(docker inspect --format '{{.Image}}' "$db")" "gradient-monitor-db:$stamp"
sed -E "s/^( *image: gradient-monitor-[a-z]+):.*/\1:$stamp/" "$source_dir/deploy/release/compose.yaml" > "$backup/compose.new.yaml"
compose -f "$backup/compose.new.yaml" config --quiet

compose -f "$target/compose.yaml" exec -T db pg_dump -U uamonitor -d uamonitor -Fc < /dev/null > "$backup/database.dump"
compose -f "$target/compose.yaml" exec -T db pg_restore --list < "$backup/database.dump" > /dev/null
cp -- "$target/compose.yaml" "$backup/compose.yaml"
echo "Backup: $backup"

rollback="cp '$backup/compose.yaml' '$target/compose.yaml' && cd '$target' && docker compose -p $project up -d --pull never --wait && docker compose -p $project restart proxy"
trap 'echo "Update failed. Return to the old version with:" >&2; echo "$rollback" >&2' ERR
cp -- "$backup/compose.new.yaml" "$target/compose.yaml"
compose -f "$target/compose.yaml" up -d --no-build --pull never --wait
# Nginx must resolve the new backend/frontend container addresses.
compose -f "$target/compose.yaml" restart proxy
compose -f "$target/compose.yaml" exec -T proxy nginx -t < /dev/null
trap - ERR
compose -f "$target/compose.yaml" ps
echo 'Update complete.'
echo "To return to the old version: $rollback"
