#!/usr/bin/env bash
# MeshDisk for Linux as a .deb (Debian, Ubuntu, Raspberry Pi OS): the desktop app with an icon
# in the notification area, Syncthing included.
#
#   installer/linux/build-deb.sh 0.4.1 amd64
#
# Expects dist/linux-<arch>/meshdisk-desktop and dist/linux-<arch>/syncthing
# (see .github/workflows/container.yml). Writes dist/meshdisk_<arch>.deb – without the version
# in the name, so releases/latest/download/meshdisk_amd64.deb always gives the newest.
#
# Installed: /usr/lib/meshdisk (program + Syncthing), /usr/bin/meshdisk, start menu entry and
# icons. Each user's data lives in ~/.local/share/meshdisk and stays when uninstalling.
set -euo pipefail
version=$1 arch=$2
root=$(cd "$(dirname "$0")/../.." && pwd)
src=$root/dist/linux-$arch
pkg=$root/dist/deb-$arch
# Debian versions: 0.4.1-dev -> 0.4.1~dev (sorts before 0.4.1)
debver=${version//-/\~}

rm -rf "$pkg"
install -d "$pkg/DEBIAN" "$pkg/usr/lib/meshdisk" "$pkg/usr/bin" "$pkg/usr/share/applications" \
  "$pkg/usr/share/doc/meshdisk"
install -m 755 "$src/meshdisk-desktop" "$src/syncthing" "$pkg/usr/lib/meshdisk/"
ln -s ../lib/meshdisk/meshdisk-desktop "$pkg/usr/bin/meshdisk"
install -m 644 "$root/installer/linux/meshdisk.desktop" "$pkg/usr/share/applications/"
for s in 48 64 128 256; do
  install -D -m 644 "$root/installer/linux/icons/meshdisk-$s.png" \
    "$pkg/usr/share/icons/hicolor/${s}x${s}/apps/meshdisk.png"
done
{
  echo "Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/"
  echo "Upstream-Name: MeshDisk"
  echo "Source: https://github.com/VGottselig/meshdisk"
  echo
  echo "Comment:"
  sed 's/^/ /; s/^ $/ ./' "$root/installer/THIRD_PARTY.txt"
  echo
  echo "Files: *"
  echo "Copyright: MeshDisk contributors"
  echo "License: AGPL-3.0"
  sed 's/^/ /; s/^ $/ ./' "$root/LICENSE"
  echo
  echo "Files: usr/lib/meshdisk/syncthing"
  echo "Copyright: The Syncthing Authors"
  echo "License: MPL-2.0"
  sed 's/^/ /; s/^ $/ ./' "$root/third_party/syncthing-LICENSE.txt"
} > "$pkg/usr/share/doc/meshdisk/copyright"

size=$(du -sk --exclude=DEBIAN "$pkg" | cut -f1)
cat > "$pkg/DEBIAN/control" <<EOF
Package: meshdisk
Version: $debver
Architecture: $arch
Maintainer: MeshDisk <noreply@meshdisk.com>
Installed-Size: $size
Depends: libc6
Recommends: xdg-utils
Suggests: gnome-shell-extension-appindicator
Section: utils
Priority: optional
Homepage: https://meshdisk.com
Description: Encrypted backup among family and friends
 MeshDisk backs up your folders encrypted on the devices of your family and
 friends – no cloud, no central server. Everyone lends some disk space to the
 group. Runs in the background with an icon in the notification area; the web
 interface opens in the browser. Syncthing is included.
EOF

# removing the package: stop the running MeshDisk instances (and the Syncthing they started)
cat > "$pkg/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = remove ]; then
  pkill -f '^/usr/lib/meshdisk/' || true
fi
exit 0
EOF
chmod 755 "$pkg/DEBIAN/prerm"

out=$root/dist/meshdisk_${arch}.deb
dpkg-deb --root-owner-group --build "$pkg" "$out"
echo "$out"
