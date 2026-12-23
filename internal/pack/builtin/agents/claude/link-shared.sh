#!/bin/sh
# link-shared.sh <saved config> <home>: makes the home read the saved
# config's skills, subagents and commands (D285): a link for each, unless
# the home has its own version of it. A copy that is the same as the saved
# one becomes a link, so what was saved from here is read from there again.
set -eu

saved=$1
home=$2

same() { # the same files, and the same ones run
  diff -r --no-dereference "$1" "$2" >/dev/null 2>&1 &&
    [ "$(cd "$1/" 2>/dev/null && find . -type f -perm -100 | sort)" = "$(cd "$2/" 2>/dev/null && find . -type f -perm -100 | sort)" ]
}

for d in skills agents commands; do
  dir="$home/.claude/$d"
  from="$saved/.claude/$d"
  [ ! -L "$dir" ] || continue # the user's own arrangement
  for l in "$dir"/* "$dir"/.[!.]*; do
    if [ -L "$l" ] && [ ! -e "$l" ] && [ "$(readlink "$l")" = "$from/${l##*/}" ]; then
      rm -f "$l" # no longer saved
    fi
  done
  for s in "$from"/* "$from"/.[!.]*; do
    [ -e "$s" ] || continue
    own="$dir/${s##*/}"
    if [ -L "$own" ]; then
      continue
    elif [ -e "$own" ]; then
      same "$s" "$own" || continue
      rm -rf "$own"
    fi
    mkdir -p "$dir"
    ln -s "$s" "$own"
  done
done
