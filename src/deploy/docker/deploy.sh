#!/usr/bin/env bash
set +x
set -euo pipefail

deploy_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
compose_file="$deploy_dir/compose.yaml"
if [[ ${1:-} == --source ]]; then
  compose_file="$deploy_dir/compose.source.yaml"
  export SYNCCAT_VERSION="$(tr -d '\r\n' < "$deploy_dir/../../VERSION")"
  shift
fi
with_updater=false
if [[ ${1:-} == --with-updater ]]; then
  [[ $EUID == 0 && -f "$deploy_dir/synccat-updater" && -f "$deploy_dir/install-updater.py" && -d /run/systemd/system && "$compose_file" == */compose.yaml ]] && command -v python3 >/dev/null || {
    echo '自动接入需要 root、systemd、Python 3 和正式离线包。' >&2
    exit 2
  }
  with_updater=true
  shift
fi
if (( $# != 0 )); then
  printf '用法：bash deploy.sh [--source | --with-updater]\n' >&2
  exit 2
fi

compose=(docker compose -p "${COMPOSE_PROJECT_NAME:-synccat}" -f "$compose_file")
if [[ -f .env ]]; then
  compose+=(--env-file "$PWD/.env")
fi

settings="$("${compose[@]}" config --environment | sed -n '/^SYNCCAT_ACTIVATION_CODE=/p; /^SYNCCAT_NAS_SPACE_DIR=/p; /^SYNCCAT_UPDATE_SOCKET_DIR=/p')"
code="$(sed -n 's/^SYNCCAT_ACTIVATION_CODE=//p' <<< "$settings")"
nas_directory="$(sed -n 's/^SYNCCAT_NAS_SPACE_DIR=//p' <<< "$settings")"
socket_dir="$(sed -n 's/^SYNCCAT_UPDATE_SOCKET_DIR=//p' <<< "$settings")"
unset settings
if [[ -n "$nas_directory" ]]; then
  compose+=(-f "$deploy_dir/compose.nas.yaml")
fi
if [[ -n "$socket_dir" ]]; then
  compose+=(-f "$deploy_dir/compose.update.yaml")
fi
if [[ -z "$code" ]]; then
  if [[ "$compose_file" == */compose.source.yaml ]]; then
    "${compose[@]}" build synccat
  fi
  activation="$("${compose[@]}" run --rm --no-deps -T --pull never synccat web-activation-status)"
  case "$activation" in
    configured) ;;
    required)
      if [[ ! -t 0 ]]; then
        printf '首次部署需要六位数字激活码。请先主动向部署发起人询问，再通过 SYNCCAT_ACTIVATION_CODE 提供。\n' >&2
        exit 2
      fi
      until [[ "$code" =~ ^[0-9]{6}$ ]]; do
        printf '请输入六位数字激活码：' >&2
        if ! IFS= read -rs code; then
          printf '\n已取消部署。\n' >&2
          exit 2
        fi
        printf '\n' >&2
      done
      ;;
    *) printf '无法确认管理员设置状态。\n' >&2; exit 1 ;;
  esac
elif [[ ! "$code" =~ ^[0-9]{6}$ ]]; then
  printf 'SYNCCAT_ACTIVATION_CODE 必须由六位数字组成。\n' >&2
  exit 2
fi

export SYNCCAT_ACTIVATION_CODE="$code"
if [[ "$compose_file" == */compose.source.yaml && -z "${activation:-}" ]]; then
  "${compose[@]}" build synccat
fi

# Discover the actual named volume on the host. Never mount the Docker socket in the app.
volume="${COMPOSE_PROJECT_NAME:-synccat}_space-data"
if ! docker volume inspect "$volume" >/dev/null 2>&1; then
  "${compose[@]}" create --no-recreate --no-build --pull never synccat
fi
mountpoint="$(docker volume inspect --format '{{.Mountpoint}}' "$volume" 2>/dev/null || true)"
if [[ "$mountpoint" == /* ]]; then
  export SYNCCAT_VOLUME_HOST_ROOT="$mountpoint"
fi
"${compose[@]}" up -d --no-build --pull never --wait
if $with_updater; then
  python3 "$deploy_dir/install-updater.py" --project "${COMPOSE_PROJECT_NAME:-synccat}"
fi
