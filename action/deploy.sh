#!/usr/bin/env bash
set -euo pipefail

if [ -z "${HTFI_TOKEN:-}" ]; then
  echo "::error::The token input is empty. Add an HTFI Cloud token as a repository secret and pass it as token." && exit 1
fi

args=(deploy)
if [ -n "${INPUT_DIR:-}" ]; then args+=("$INPUT_DIR"); fi
if [ -n "${INPUT_SITE:-}" ]; then args+=(--site "$INPUT_SITE"); fi

prod="${INPUT_PRODUCTION:-auto}"
if [ "$prod" = auto ]; then
  if [ -n "${DEFAULT_BRANCH:-}" ] && [ "${GITHUB_REF:-}" = "refs/heads/$DEFAULT_BRANCH" ]; then prod=true; else prod=false; fi
fi
case "$prod" in
  true) args+=(--prod) ;;
  false) ;;
  *) echo "::error::production must be true, false or auto, not $prod" && exit 1 ;;
esac
case "${INPUT_SPA:-false}" in
  true) args+=(--spa) ;;
  false) ;;
  *) echo "::error::spa must be true or false, not $INPUT_SPA" && exit 1 ;;
esac

if ! out=$(htfi "${args[@]}" --json); then
  msg=$(jq -r '.error.message // empty' <<<"$out" 2>/dev/null || true)
  echo "::error::${msg:-htfi deploy failed. See the log above.}"
  exit 1
fi
id=$(jq -r .id <<<"$out")
url=$(jq -r '.site_url // .url' <<<"$out")
preview=$(jq -r .url <<<"$out")
status=$(jq -r .status <<<"$out")
live=$(jq -r .live <<<"$out")
site=$(jq -r .site <<<"$out")
{
  echo "deploy-id=$id"
  echo "url=$url"
  echo "preview-url=$preview"
  echo "status=$status"
  echo "live=$live"
} >>"${GITHUB_OUTPUT:-/dev/null}"

if [ "$status" = held ]; then
  line="Deploy $id of $site is waiting for review: $(jq -r .held_reason <<<"$out"). It goes live once it's approved."
  echo "::notice::$line"
elif [ "$live" = true ]; then
  line="Deploy $id of $site is live at $url (this deploy: $preview)"
else
  line="Preview of $site: $url"
fi
echo "$line"
echo "$line" >>"${GITHUB_STEP_SUMMARY:-/dev/null}"
