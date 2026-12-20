#!/usr/bin/env bash
set -euo pipefail

export PATH="/var/lib/openbot/OpenBot/Shared/toolchains/go/bin:/var/lib/openbot/OpenBot/Shared/toolchains/node/bin:$PATH"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/../.." && pwd)"
VERSION="1.0.0"
ARCH="amd64"
PKG_NAME="tuxdrive_${VERSION}_${ARCH}"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

BIN_PATH="$REPO_DIR/dist/tuxdrive"
if [ ! -x "$BIN_PATH" ]; then
  echo "Compilando binário tuxdrive..."
  mkdir -p "$REPO_DIR/dist"
  (cd "$REPO_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$BIN_PATH" ./cmd/tuxdrive)
fi

STAGE="$WORK_DIR/$PKG_NAME"
mkdir -p "$STAGE/DEBIAN" \
         "$STAGE/usr/bin" \
         "$STAGE/usr/lib/systemd/user" \
         "$STAGE/usr/share/applications" \
         "$STAGE/usr/share/icons/hicolor/scalable/apps" \
         "$STAGE/usr/share/kio/servicemenus" \
         "$STAGE/usr/share/doc/tuxdrive/nautilus"

install -m 0755 "$BIN_PATH" "$STAGE/usr/bin/tuxdrive"
install -m 0644 "$REPO_DIR/packaging/systemd/tuxdrive.service" "$STAGE/usr/lib/systemd/user/tuxdrive.service"
install -m 0644 "$REPO_DIR/packaging/desktop/tuxdrive.desktop" "$STAGE/usr/share/applications/tuxdrive.desktop"
install -m 0644 "$REPO_DIR/packaging/icons/tuxdrive.svg" "$STAGE/usr/share/icons/hicolor/scalable/apps/tuxdrive.svg"
install -m 0644 "$REPO_DIR/packaging/dolphin/tuxdrive.desktop" "$STAGE/usr/share/kio/servicemenus/tuxdrive.desktop"
install -m 0755 "$REPO_DIR/packaging/nautilus/"* "$STAGE/usr/share/doc/tuxdrive/nautilus/"
install -m 0644 "$REPO_DIR/LICENSE" "$STAGE/usr/share/doc/tuxdrive/LICENSE"

INSTALLED_SIZE="$(du -sk "$STAGE/usr" | awk '{print $1}')"

cat > "$STAGE/DEBIAN/control" <<EOF
Package: tuxdrive
Version: ${VERSION}
Section: net
Priority: optional
Architecture: ${ARCH}
Installed-Size: ${INSTALLED_SIZE}
Maintainer: TuxDrive Contributors <opensource@tuxdrive.local>
Depends: ca-certificates, xdg-utils
Recommends: libnotify-bin
Homepage: https://github.com/tuxdrive/tuxdrive
Description: Sincronizador bidirecional Google Drive para Linux
 Cliente open-source (MIT) em Go com espelhamento local 3-vias,
 multiplas contas, Shared Drives, Google Docs, Selective Sync,
 fila de conflitos e painel Web local.
EOF

mkdir -p "$REPO_DIR/dist"
chmod -R a+rX,go-w "$STAGE"
chmod 0755 "$STAGE/DEBIAN"
OUT_DEB="$REPO_DIR/dist/${PKG_NAME}.deb"
dpkg-deb --build --root-owner-group "$STAGE" "$OUT_DEB"

(cd "$REPO_DIR/dist" && sha256sum tuxdrive "${PKG_NAME}.deb" > SHA256SUMS)
echo "Pacote gerado: $OUT_DEB"
