#!/bin/sh
# tagent autobuild runner: `make install` from the main checkout, one build at a time.
# Started detached by scripts/autobuild-hook.sh. Log: ~/.local/state/tagent/autobuild.log
# Env: AUTOBUILD_DEBOUNCE seconds to wait for more commits before building (default 3).
unset GIT_DIR GIT_INDEX_FILE GIT_WORK_TREE
root=$(cd "$(dirname "$0")/.." && pwd -P) || exit 0
state=$HOME/.local/state/tagent
mkdir -p "$state" 2>/dev/null || exit 0
log=$state/autobuild.log
lock=$state/autobuild.lock
pending=$state/autobuild.pending
{ : >>"$log"; } 2>/dev/null || exit 0
tail -n 500 "$log" >"$log.tmp" 2>/dev/null && mv -f "$log.tmp" "$log"
exec >>"$log" 2>&1
say() { echo "$(date '+%Y-%m-%d %H:%M:%S') autobuild: $*"; }

cd "$root" || exit 0
if [ "$(git rev-parse --git-dir)" != "$(git rev-parse --git-common-dir)" ]; then
  say "refusing to build from a worktree ($root); use the main checkout"
  exit 1
fi

# Lock = a symlink whose target is the holder's pid. ln -s is atomic (macOS has no flock),
# and the pid is in place the moment the lock exists, so no runner can see a half-taken lock.
if ! ln -s "$$" "$lock" 2>/dev/null; then
  pid=$(readlink "$lock" 2>/dev/null)
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    # A build is running: ask it for one more build, then wait a moment. If the holder
    # has already left, take over, because the change may have landed after its last check.
    touch "$pending"
    sleep 1
    ln -s "$$" "$lock" 2>/dev/null || exit 0
    [ -e "$pending" ] || { rm -f "$lock"; exit 0; }
  else
    say "stale lock (pid ${pid:-none}), taking over"
    rm -f "$lock"
    ln -s "$$" "$lock" 2>/dev/null || exit 0
  fi
fi
trap 'rm -f "$lock"' EXIT
trap 'exit 1' HUP INT TERM

delay=${AUTOBUILD_DEBOUNCE:-3}
rc=0
while :; do
  sleep "$delay"
  rm -f "$pending"
  say "make install"
  make install >"$state/autobuild.out" 2>&1
  rc=$?
  cat "$state/autobuild.out"
  rm -f "$state/autobuild.out"
  if [ $rc -eq 0 ]; then
    say "ok"
  else
    say "FAILED (exit $rc); see the output above"
    tmux display-message "tagent autobuild failed: see $log" >/dev/null 2>&1 ||
      say "could not show the tmux message"
  fi
  [ -e "$pending" ] || break
  say "a change arrived during the build; building once more"
done
exit $rc
