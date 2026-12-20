#!/bin/bash
# Writes a signed apt repository from a directory of .deb files:
# repo.sh <debs dir> <out dir> <signing key fingerprint>
#
# The result is static files: suite "stable", component "main", for amd64 and
# arm64. Needs apt-utils and gpg with the private key.
set -euo pipefail

debs=$1
out=$2
key=$3
[ ! -e "$out" ] || { echo "$out already exists" >&2; exit 1; }
mkdir -p "$out/pool/main/h/hb"
out=$(cd "$out" && pwd)
cp "$debs"/*.deb "$out/pool/main/h/hb/"
cd "$out"

for arch in amd64 arm64; do
  dir=dists/stable/main/binary-$arch
  mkdir -p "$dir"
  apt-ftparchive --arch "$arch" packages pool > "$dir/Packages"
  grep -q '^Package: hb$' "$dir/Packages" || { echo "no package for $arch" >&2; exit 1; }
  gzip -9nk "$dir/Packages"
  # by hash too: a cache may still serve the old index beside the new Release
  for f in Packages Packages.gz; do
    install -Dm644 "$dir/$f" "$dir/by-hash/SHA256/$(sha256sum "$dir/$f" | cut -d' ' -f1)"
  done
done

release=$(apt-ftparchive \
  -o APT::FTPArchive::Release::Origin=Aetherfield \
  -o APT::FTPArchive::Release::Label=hb \
  -o APT::FTPArchive::Release::Suite=stable \
  -o APT::FTPArchive::Release::Codename=stable \
  -o APT::FTPArchive::Release::Architectures="amd64 arm64" \
  -o APT::FTPArchive::Release::Components=main \
  -o APT::FTPArchive::Release::Acquire-By-Hash=yes \
  release dists/stable)
echo "$release" > dists/stable/Release
gpg --batch --yes --digest-algo SHA512 -u "$key" --clearsign -o dists/stable/InRelease dists/stable/Release
gpg --batch --yes --digest-algo SHA512 -u "$key" --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
gpg --batch --armor --export "$key" > hb.asc
[ -s hb.asc ]
