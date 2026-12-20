#!/bin/bash
# Writes the unsigned source packages for a Launchpad PPA, one for each Ubuntu
# series: source.sh <tag> <out dir> [series ...]
#
# Launchpad builds from source and without a network, so the original tarball
# holds the vendored modules. All series share that tarball, and it must be the
# same bytes in every upload of a version: nothing in it depends on the day or
# the machine.
#
# Needs git with the tag, the Go of go.mod, dpkg-dev and xz. PPA_REVISION (1)
# is for uploading the same release again after a change to the packaging.
set -euo pipefail

tag=$1
out=$(mkdir -p "$2" && cd "$2" && pwd)
shift 2
[ $# -gt 0 ] || set -- jammy noble resolute stonking
repo=$(git rev-parse --show-toplevel)
here=$(cd "$(dirname "$0")" && pwd)
version=${tag#v}
[[ $version =~ ^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$ ]] || { echo "$tag is not a release tag" >&2; exit 1; }
commit=$(git rev-parse --verify "$tag^{commit}")
time=$(git show -s --format=%ct "$commit")
revision=${PPA_REVISION:-1}

# the number in front of each series' codename, so that a newer Ubuntu's
# package is the newer version
number() {
  case $1 in
    jammy) echo 22.04 ;;
    noble) echo 24.04 ;;
    resolute) echo 26.04 ;;
    stonking) echo 26.10 ;;
    *) echo "unknown Ubuntu series $1" >&2; return 1 ;;
  esac
}

work=$(mktemp -d)
trap 'chmod -R u+w "$work"; rm -rf "$work"' EXIT
tree=$work/hb-$version
mkdir "$tree"
git -C "$repo" archive "$commit" | tar -x -C "$tree"
(
  cd "$tree"
  # before vendoring: it looks for licences in the module cache
  timeout 300 go run ./scripts/licenses docs/licenses/GO-MODULES.txt
  go mod vendor
)
# what `hb --version` says
echo "$version+$(date -u -d "@$time" +%Y%m%d).$(git rev-list --count "$commit").g$(git rev-parse --short=7 "$commit")" > "$tree/HB_VERSION"
tar -C "$work" --sort=name --format=gnu --mtime="@$time" --owner=0 --group=0 --numeric-owner --mode=u+rw,go=rX \
  -cf - "hb-$version" | xz -T1 -6 > "$out/hb_$version.orig.tar.xz"

for series in "$@"; do
  n=$(number "$series")
  rm -rf "$tree/debian"
  cp -r "$here/debian" "$tree/debian"
  # whatever the checkout says: debhelper runs a config file that is executable
  find "$tree/debian" -type f -exec chmod 644 {} +
  chmod 755 "$tree/debian/rules"
  cat > "$tree/debian/changelog" <<EOF
hb ($version-0ppa$revision~ubuntu$n.1) $series; urgency=medium

  * Release $version: https://github.com/Aetherfield/hb-cli/releases/tag/v$version

 -- Aetherfield <Aetherfield@users.noreply.github.com>  $(date -u -R -d "@$time")
EOF
  cp "$out/hb_$version.orig.tar.xz" "$work/"
  (cd "$tree" && dpkg-buildpackage -S -sa -d -nc -us -uc)
  mv "$work"/hb_*ubuntu"$n"* "$out/"
done
