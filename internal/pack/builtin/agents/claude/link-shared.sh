#!/bin/sh
# link-shared.sh <saved config> <home>: makes the home read the saved
# config's skills, subagents, commands (D285) and plugins (D296): a link for
# each, unless the home has its own version of it. A copy that is the same as
# the saved one becomes a link, so what was saved from here is read from there
# again.
set -eu

saved=$1
home=$2

same() { # the same files, and the same ones run; what Claude Code notes in a plugin's folder is no part of it
  diff -r --no-dereference -x .in_use -x .orphaned_at -x .railswitch-saved "$1" "$2" >/dev/null 2>&1 &&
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

# Plugins. Claude Code finds them by its own records, which name a folder for
# each plugin version and each marketplace, so these are put in the home too.
# A marketplace is a copy of its catalog with the installed plugins (it
# refuses a linked one as corrupted), marked by .railswitch-saved: an update
# in the worktree replaces the folder, mark and all.
plugins="$home/.claude/plugins"
from="$saved/.claude/plugins"
[ ! -L "$plugins" ] || exit 0
[ -e "$from" ] || [ -e "$plugins" ] || [ -e "$saved/.claude/settings.json" ] || exit 0
mkdir -p "$plugins"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
tab=$(printf '\t')

object() { # a JSON file, {} when there is none
  if [ -s "$1" ]; then cat "$1"; else echo '{}'; fi
}

folders() { # <records file> <key> <folder>: "<id> <path in the folder>" of each
  object "$1" | jq -r --arg key "$2" --arg at "/home/appuser/.claude/plugins/$3/" '
    (if $key == "installPath" then .plugins // {} else . end) | to_entries[] | .key as $id
    | [.value | .. | objects | .[$key] | strings | select(startswith($at)) | .[($at | length):]
       | select(split("/") | all(. != "" and . != "." and . != ".."))]
    | unique[] | [$id, .] | @tsv'
}

ours() { # <folder> <path>: the home has it from the saved config, or the same
  h="$plugins/$1/$2"
  s="$from/.$1/$2"
  if [ -L "$h" ]; then
    [ "$(readlink "$h")" = "$s" ]
    return
  fi
  if [ "$1" = marketplaces ] && [ -d "$h" ]; then
    [ ! -e "$h/.railswitch-saved" ] || return 0
    h="$h/.claude-plugin"
    s="$s/.claude-plugin"
  fi
  same "$s" "$h"
}

take() { # <records file> <key> <folder>: which records the home has from the saved config, and their folders
  : >"$tmp/own"
  : >"$tmp/ours"
  folders "$plugins/$1" "$2" "$3" >"$tmp/home"
  folders "$from/$1" "$2" "$3" >"$tmp/saved"
  while IFS=$tab read -r id p; do
    if [ ! -e "$plugins/$3/$p" ] && [ ! -L "$plugins/$3/$p" ]; then
      continue # nothing to keep, if the saved config has it
    elif ! ours "$3" "$p"; then
      echo "$id" >>"$tmp/own"
    else
      echo "$id" >>"$tmp/ours"
      [ -e "$from/.$3/$p" ] || rm -rf "${plugins:?}/$3/$p" # no longer saved
    fi
  done <"$tmp/home"
  while IFS=$tab read -r id p; do
    to="$plugins/$3/$p"
    if [ ! -e "$from/.$3/$p" ] || grep -qxF -- "$id" "$tmp/own"; then
      continue
    fi
    echo "$id" >>"$tmp/ours"
    rm -rf "$to"
    mkdir -p "$(dirname "$to")"
    if [ "$3" = marketplaces ]; then
      cp -R "$from/.$3/$p" "$to"
      [ ! -d "$to" ] || : >"$to/.railswitch-saved"
    else
      ln -s "$from/.$3/$p" "$to"
    fi
  done <"$tmp/saved"
}

# merge <file> <key> <name>: puts the saved values at <key> (. for all of it)
# of a JSON file into the home's. What the home changed since it last took
# them stays; that is known from .railswitch-saved.json, under <name>.
taken="$plugins/.railswitch-saved.json"
merge() {
  object "$home/.claude/$1" >"$tmp/h"
  object "$saved/.claude/$1" >"$tmp/s"
  object "$taken" >"$tmp/t"
  jq -n --arg key "$2" --arg name "$3" --rawfile own "$tmp/own" --rawfile ours "$tmp/ours" \
    --slurpfile h "$tmp/h" --slurpfile s "$tmp/s" --slurpfile t "$tmp/t" '
    def at: if $key == "." then [] else [$key] end;
    def values_of: getpath(at) // {};
    ($h[0] | values_of) as $home | ($s[0] | values_of) as $saved | ($t[0][$name] // {}) as $taken
    | ($own | split("\n")) as $own | ($ours | split("\n")) as $ours
    | (reduce (($home + $saved + $taken) | keys[]) as $k ($home;
        if ($own | index([$k])) then .
        elif ($ours | index([$k])) or $home[$k] == $taken[$k] then
          if $saved | has($k) then .[$k] = $saved[$k] else del(.[$k]) end
        else . end)) as $new
    | {home: (if $key == "." then $new
              elif $new == $home then $h[0]
              else (if $name == "plugins" then ($s[0] | del(.plugins)) else {} end) + $h[0] | .[$key] = $new end),
       taken: ($t[0] | .[$name] = $saved)}' >"$tmp/new"
  put home "$tmp/h" "$home/.claude/$1"
  put taken "$tmp/t" "$taken"
}

put() { # <key of the result> <as it was> <file>: written only when it changed
  jq ".$1" "$tmp/new" >"$tmp/out"
  if ! jq -e --slurpfile was "$2" '. == $was[0]' "$tmp/out" >/dev/null; then
    cat "$tmp/out" >"$3.tmp.$$"
    mv "$3.tmp.$$" "$3"
  fi
}

take known_marketplaces.json installLocation marketplaces
merge plugins/known_marketplaces.json . marketplaces
take installed_plugins.json installPath cache
[ ! -d "$plugins/cache" ] || # links to versions no longer saved, which no record names
  find "$plugins/cache" -mindepth 3 -maxdepth 3 -type l -lname "$from/.cache/*" ! -exec test -e {} \; -delete
merge plugins/installed_plugins.json plugins plugins
: >"$tmp/own"
: >"$tmp/ours"
merge settings.json enabledPlugins enabledPlugins
merge settings.json extraKnownMarketplaces extraKnownMarketplaces

# A catalog can name a plugin by a path in the marketplace. Claude Code looks
# there too: without its files /plugin doesn't show it as installed, and
# installing it again installs an empty one. So an installed plugin's are put
# there, and a plugin that is the whole marketplace and isn't installed is
# left out of the catalog: it takes an update of the marketplace first.
folders "$plugins/installed_plugins.json" installPath cache >"$tmp/installed"
for m in "$plugins"/marketplaces/*; do
  catalog="$m/.claude-plugin/marketplace.json"
  [ -e "$m/.railswitch-saved" ] && [ -f "$catalog" ] || continue
  cp "$catalog" "$tmp/catalog"
  : >"$tmp/names"
  while IFS=$tab read -r id p; do
    [ "${id##*@}" = "${m##*/}" ] && [ -d "$plugins/cache/$p" ] || continue
    echo "${id%@*}" >>"$tmp/names"
    src=$(jq -r --arg name "${id%@*}" '(.metadata.pluginRoot // ".") as $root
      | first(.plugins[]? | select(.name == $name) | .source | strings)
      | if startswith("./") then . else $root + "/" + . end
      | split("/") | select(all(. != "..")) | map(select(. != "" and . != ".")) | "./" + join("/")' "$tmp/catalog")
    [ -n "$src" ] || continue
    mkdir -p "$m/$src"
    cp -R "$plugins/cache/$p/." "$m/$src"
  done <"$tmp/installed"
  jq --rawfile names "$tmp/names" '($names | split("\n")) as $names
    | (.plugins | arrays) |= map(select((.source | type == "string" and test("^[./]*$") | not) or (.name | IN($names[]))))' "$tmp/catalog" >"$catalog"
done
