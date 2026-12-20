#!/usr/bin/env bash
# The browser extension's release files (D262, docs/extension.md), run by
# .github/workflows/release.yml after the binaries are built, into dist/:
#
#   railswitch-chrome.zip  the extension's folder, for Chrome's Load unpacked
#   railswitch.xpi         signed by Mozilla (unlisted), for Firefox and Zen
#   updates.json           what the manifest's update_url reads
#
# Mozilla signs a version once, so a release whose extension version the
# previous release already carries reuses that release's railswitch.xpi
# and update link. Without AMO keys it writes only the zip and warns.
#
# Needs: TAG, GITHUB_REPOSITORY, GH_TOKEN; AMO_JWT_ISSUER and
# AMO_JWT_SECRET to sign; jq, zip, gh, npx.
set -euo pipefail

src=internal/extension/files
id=railswitch@jbigler.github.io
version=$(jq -r .version "$src/manifest.json")
mkdir -p dist
rm -rf dist/ext dist/prev
(cd "$src" && zip -qrX "$OLDPWD/dist/railswitch-chrome.zip" .)

link=""
prev=$(gh release view --repo "$GITHUB_REPOSITORY" --json tagName --jq .tagName 2>/dev/null || true)
if [[ -n $prev ]] && gh release download "$prev" --repo "$GITHUB_REPOSITORY" --pattern updates.json --dir dist/prev 2>/dev/null; then
  link=$(jq -r --arg id "$id" --arg v "$version" '.addons[$id].updates[]? | select(.version == $v) | .update_link' dist/prev/updates.json)
fi
if [[ -n $link ]]; then
  echo "extension $version was signed for an earlier release: reusing $link"
  gh release download "$prev" --repo "$GITHUB_REPOSITORY" --pattern railswitch.xpi --dir dist
else
  if [[ -z ${AMO_JWT_ISSUER:-} || -z ${AMO_JWT_SECRET:-} ]]; then
    echo "::warning::AMO_JWT_ISSUER and AMO_JWT_SECRET are not set: this release has no signed extension for Firefox"
    exit 0
  fi
  # The keys go through the environment, never argv (D33).
  WEB_EXT_API_KEY=$AMO_JWT_ISSUER WEB_EXT_API_SECRET=$AMO_JWT_SECRET \
    npx --yes web-ext@8 sign --channel unlisted --source-dir "$src" --artifacts-dir dist/ext
  mv dist/ext/*.xpi dist/railswitch.xpi
  link="https://github.com/$GITHUB_REPOSITORY/releases/download/$TAG/railswitch.xpi"
fi
hash="sha256:$(sha256sum dist/railswitch.xpi | cut -d' ' -f1)"
jq -n --arg id "$id" --arg v "$version" --arg link "$link" --arg hash "$hash" \
  '{addons: {($id): {updates: [{version: $v, update_link: $link, update_hash: $hash}]}}}' >dist/updates.json
echo "extension $version: dist/railswitch.xpi, dist/updates.json"
