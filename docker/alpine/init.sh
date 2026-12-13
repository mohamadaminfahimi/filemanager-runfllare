#!/bin/sh

set -e

# Ensure configuration exists
if [ ! -f "/config/settings.json" ]; then
  cp -a /defaults/settings.json /config/settings.json
fi

# Resolve desired runtime owner from FB_OWNER, OWNER, PUID/PGID, or UID/GID
if [ -z "${FB_OWNER:-}" ]; then
  if [ -n "${OWNER:-}" ]; then
    FB_OWNER="$OWNER"
  elif [ -n "${PUID:-}" ] || [ -n "${PGID:-}" ]; then
    _uid="${PUID:-${PGID}}"
    _gid="${PGID:-${_uid}}"
    FB_OWNER="${_uid}:${_gid}"
  elif [ -n "${UID:-}" ] || [ -n "${GID:-}" ]; then
    _uid="${UID:-1000}"
    _gid="${GID:-1000}"
    FB_OWNER="${_uid}:${_gid}"
  fi
  if [ -n "${FB_OWNER:-}" ]; then
    export FB_OWNER
  fi
fi

# Ensure internal config/database/cache directories are writable by the target owner
# without modifying ownership of the mounted data root (/srv).
if [ "$(id -u)" -eq 0 ] && [ -n "${FB_OWNER:-}" ]; then
  _owner_user="${FB_OWNER%%:*}"
  _owner_group=""
  case "$FB_OWNER" in
    *:*) _owner_group="${FB_OWNER#*:}" ;;
  esac
  if [ -z "$_owner_group" ]; then
    if id -g "$_owner_user" >/dev/null 2>&1; then
      _owner_group="$(id -g "$_owner_user")"
    else
      _owner_group="$_owner_user"
    fi
  fi
  chown -R "${_owner_user}:${_owner_group}" /config /database 2>/dev/null || true
  if [ -n "${FB_CACHE_DIR:-}" ] && [ -d "${FB_CACHE_DIR}" ]; then
    chown -R "${_owner_user}:${_owner_group}" "${FB_CACHE_DIR}" 2>/dev/null || true
  fi
fi

# Extract config file path from arguments
config_file=""
next_is_config=0
for arg in "$@"; do
  if [ "$next_is_config" -eq 1 ]; then
    config_file="$arg"
    break
  fi
  case "$arg" in
    -c|--config)
      next_is_config=1
      ;;
    -c=*|--config=*)
      config_file="${arg#*=}"
      break
      ;;
  esac
done

# If no config argument is provided, set the default and add it to the args
if [ -z "$config_file" ]; then
  config_file="/config/settings.json"
  set -- --config=/config/settings.json "$@"
fi

exec filebrowser "$@"
