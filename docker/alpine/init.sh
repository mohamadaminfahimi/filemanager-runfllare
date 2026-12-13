#!/bin/sh

set -e

# Ensure configuration exists
if [ ! -f "/config/settings.json" ]; then
  cp -a /defaults/settings.json /config/settings.json
fi

# Extract CLI --owner and --config arguments if provided
cli_owner=""
config_file=""
next_is=""
for arg in "$@"; do
  if [ "$next_is" = "config" ]; then
    config_file="$arg"
    next_is=""
    continue
  fi
  if [ "$next_is" = "owner" ]; then
    cli_owner="$arg"
    next_is=""
    continue
  fi
  case "$arg" in
    -c|--config)
      next_is="config"
      ;;
    -c=*|--config=*)
      config_file="${arg#*=}"
      ;;
    --owner)
      next_is="owner"
      ;;
    --owner=*)
      cli_owner="${arg#*=}"
      ;;
  esac
done

# Resolve Process Owner independently from File Owner (FB_FILE_OWNER).
# Priority matches cmd/root.go:
#   1. --owner CLI flag
#   2. FB_OWNER
#   3. FB_UID / FB_GID
#   4. OWNER (legacy)
#   5. PUID / PGID (legacy)
#   6. UID / GID (Dockerfile defaults: 1000:1000)
resolved_owner=""
if [ -n "$cli_owner" ]; then
  resolved_owner="$cli_owner"
elif [ -n "${FB_OWNER:-}" ]; then
  resolved_owner="$FB_OWNER"
elif [ -n "${FB_UID:-}" ] || [ -n "${FB_GID:-}" ]; then
  if [ -z "${FB_UID:-}" ]; then
    echo "ERROR: FB_GID is set without FB_UID" >&2
    exit 1
  fi
  if [ -n "${FB_GID:-}" ]; then
    resolved_owner="${FB_UID}:${FB_GID}"
  else
    resolved_owner="${FB_UID}"
  fi
elif [ -n "${OWNER:-}" ]; then
  resolved_owner="$OWNER"
elif [ -n "${PUID:-}" ] || [ -n "${PGID:-}" ]; then
  if [ -z "${PUID:-}" ]; then
    echo "ERROR: PGID is set without PUID" >&2
    exit 1
  fi
  if [ -n "${PGID:-}" ]; then
    resolved_owner="${PUID}:${PGID}"
  else
    resolved_owner="${PUID}"
  fi
elif [ -n "${UID:-}" ] || [ -n "${GID:-}" ]; then
  _fo_lower="$(printf '%s' "${FB_FILE_OWNER:-}" | tr '[:upper:]' '[:lower:]')"
  if [ -z "$_fo_lower" ] || [ "$_fo_lower" = "none" ]; then
    _uid="${UID:-1000}"
    _gid="${GID:-1000}"
    resolved_owner="${_uid}:${_gid}"
  fi
fi

if [ -z "${FB_OWNER:-}" ] && [ -n "$resolved_owner" ] && [ -z "$cli_owner" ]; then
  export FB_OWNER="$resolved_owner"
fi

# Ensure internal config/database/cache directories are writable by the target
# Process Owner without recursively modifying mounted data volumes (/srv).
if [ "$(id -u)" -eq 0 ] && [ -n "$resolved_owner" ]; then
  _owner_user="${resolved_owner%%:*}"
  _owner_group=""
  case "$resolved_owner" in
    *:*) _owner_group="${resolved_owner#*:}" ;;
  esac
  if [ -z "$_owner_group" ] && id -g "$_owner_user" >/dev/null 2>&1; then
    _owner_group="$(id -g "$_owner_user")"
  fi

  _chown_spec="$_owner_user"
  if [ -n "$_owner_group" ]; then
    _chown_spec="${_owner_user}:${_owner_group}"
  fi

  # Only adjust ownership if user/group specification is accepted; invalid values
  # are rejected cleanly by filebrowser itself before starting HTTP serving.
  chown -R "$_chown_spec" /config /database 2>/dev/null || true
  if [ -n "${FB_CACHE_DIR:-}" ] && [ -d "${FB_CACHE_DIR}" ]; then
    chown -R "$_chown_spec" "${FB_CACHE_DIR}" 2>/dev/null || true
  fi
fi

# If no config argument is provided, set the default and add it to the args
if [ -z "$config_file" ]; then
  config_file="/config/settings.json"
  set -- --config=/config/settings.json "$@"
fi

exec filebrowser "$@"
