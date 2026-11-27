#!/bin/sh
# tagent autobuild: git reference-transaction hook, installed by `make hooks`.
# Starts scripts/autobuild.sh detached when refs/heads/main moves, or when the branch
# checked out in the main checkout gets a commit. Must never block or fail a git command.
[ "${1:-}" = committed ] || exit 0
case "${TAGENT_NO_AUTOBUILD:-}" in ""|0) ;; *) exit 0 ;; esac
[ -z "${CI:-}${GITHUB_ACTIONS:-}" ] || exit 0
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE
root=$(cd "$(dirname "$0")/.." && pwd -P) || exit 0
[ -f "$root/scripts/autobuild.sh" ] || exit 0
head=$(git -C "$root" symbolic-ref -q HEAD 2>/dev/null)
hit=
while read -r _old _new ref; do
  case "$ref" in
    refs/heads/main) hit=1 ;;
    refs/heads/*) [ "$ref" = "$head" ] && hit=1 ;;
  esac
done
[ -n "$hit" ] || exit 0
nohup sh "$root/scripts/autobuild.sh" </dev/null >/dev/null 2>&1 &
exit 0
