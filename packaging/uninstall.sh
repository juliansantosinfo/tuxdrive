#!/usr/bin/env bash
set -euo pipefail

MODE="${1:---user}"
if [ "$MODE" = "--system" ]; then
  rm -f /usr/bin/tuxdrive \
        /usr/share/applications/tuxdrive.desktop \
        /usr/share/icons/hicolor/scalable/apps/tuxdrive.svg \
        /usr/lib/systemd/user/tuxdrive.service \
        /usr/share/kio/servicemenus/tuxdrive.desktop
  echo "TuxDrive removido do sistema."
else
  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user disable --now tuxdrive.service >/dev/null 2>&1 || true
  fi
  rm -f "${HOME}/.local/bin/tuxdrive" \
        "${HOME}/.local/share/applications/tuxdrive.desktop" \
        "${HOME}/.local/share/icons/hicolor/scalable/apps/tuxdrive.svg" \
        "${HOME}/.config/systemd/user/tuxdrive.service" \
        "${HOME}/.local/share/nautilus/scripts/TuxDrive - Abrir no Google Drive" \
        "${HOME}/.local/share/nautilus/scripts/TuxDrive - Copiar Link do Drive" \
        "${HOME}/.local/share/kio/servicemenus/tuxdrive.desktop"
  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user daemon-reload >/dev/null 2>&1 || true
  fi
  echo "TuxDrive removido do perfil de usuário (seus arquivos locais e banco foram preservados)."
fi
