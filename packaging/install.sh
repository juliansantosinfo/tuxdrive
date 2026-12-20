#!/usr/bin/env bash
set -euo pipefail

MODE="user"
if [ "${1:-}" = "--system" ]; then
  MODE="system"
elif [ "${1:-}" = "--user" ] || [ -z "${1:-}" ]; then
  MODE="user"
else
  echo "Uso: $0 [--user|--system]"
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
BIN_SRC="$REPO_DIR/dist/tuxdrive"

if [ ! -x "$BIN_SRC" ]; then
  echo "Binário não encontrado em $BIN_SRC. Execute 'make build' primeiro."
  exit 1
fi

if [ "$MODE" = "user" ]; then
  BIN_DIR="${HOME}/.local/bin"
  APP_DIR="${HOME}/.local/share/applications"
  ICON_DIR="${HOME}/.local/share/icons/hicolor/scalable/apps"
  SYSTEMD_DIR="${HOME}/.config/systemd/user"
  NAUTILUS_DIR="${HOME}/.local/share/nautilus/scripts"
  DOLPHIN_DIR="${HOME}/.local/share/kio/servicemenus"

  mkdir -p "$BIN_DIR" "$APP_DIR" "$ICON_DIR" "$SYSTEMD_DIR" "$NAUTILUS_DIR" "$DOLPHIN_DIR"
  install -m 0755 "$BIN_SRC" "$BIN_DIR/tuxdrive"
  install -m 0644 "$SCRIPT_DIR/desktop/tuxdrive.desktop" "$APP_DIR/tuxdrive.desktop"
  install -m 0644 "$SCRIPT_DIR/icons/tuxdrive.svg" "$ICON_DIR/tuxdrive.svg"
  sed "s|/usr/bin/tuxdrive|$BIN_DIR/tuxdrive|g" "$SCRIPT_DIR/systemd/tuxdrive.service" > "$SYSTEMD_DIR/tuxdrive.service"
  install -m 0755 "$SCRIPT_DIR/nautilus/"* "$NAUTILUS_DIR/"
  install -m 0644 "$SCRIPT_DIR/dolphin/tuxdrive.desktop" "$DOLPHIN_DIR/tuxdrive.desktop"

  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user daemon-reload >/dev/null 2>&1 || true
    systemctl --user enable --now tuxdrive.service >/dev/null 2>&1 || true
  fi
  echo "TuxDrive instalado em modo usuário ($BIN_DIR/tuxdrive)."
else
  install -m 0755 "$BIN_SRC" /usr/bin/tuxdrive
  install -m 0644 "$SCRIPT_DIR/desktop/tuxdrive.desktop" /usr/share/applications/tuxdrive.desktop
  install -m 0644 "$SCRIPT_DIR/icons/tuxdrive.svg" /usr/share/icons/hicolor/scalable/apps/tuxdrive.svg
  install -Dm 0644 "$SCRIPT_DIR/systemd/tuxdrive.service" /usr/lib/systemd/user/tuxdrive.service
  install -Dm 0644 "$SCRIPT_DIR/dolphin/tuxdrive.desktop" /usr/share/kio/servicemenus/tuxdrive.desktop
  echo "TuxDrive instalado no sistema (/usr/bin/tuxdrive)."
fi
