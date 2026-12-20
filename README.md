# TuxDrive

Sincronizador bidirecional **Google Drive para Linux** em Go (open-source, licença MIT).

## Recursos Principais
- **Sincronização Bidirecional 3-Vias** com baseline em SQLite (WAL) e detecção real de conflitos (*Manter Ambos*).
- **Múltiplas Contas Simultâneas** sem limite por e-mail (`Meu Drive`, `Compartilhados comigo`, `Drives Compartilhados`).
- **Google Docs / Sheets / Slides:** escolha por conta entre atalhos (`.gdoc`/`.gsheet`/`.gslides`), exportação Office (`.docx`/`.xlsx`/`.pptx`), `.pdf` ou ignorar.
- **Selective Sync Granular:** escolha exatamente quais pastas sincronizar localmente.
- **Segurança em Primeiro Lugar:**
  - Cofre `AES-256-GCM` (`0600`) para tokens OAuth2 e segredos.
  - OAuth 2.0 PKCE (`S256`) com BYO Client ID e listener loopback local.
  - Disjuntor de exclusão em massa (*Mass-Delete Circuit Breaker*) + lixeira local (`.tuxdrive/trash/`) + envio apenas para Lixeira do Drive.
  - Proteção contra Path Traversal e validação `Host`/`Origin` na API local (`127.0.0.1:8384`).
- **Simulador Local Google Drive v3:** incluído no binário para demonstração e testes determinísticos sem depender de conta externa.
- **Integração Linux:** `systemd --user`, `.driveignore`, notificações `notify-send`, `tray`, scripts para Nautilus e menu de contexto para KDE Dolphin.

## Uso Rápido
```bash
# Compilar e testar
make test
make build

# Iniciar daemon (API/UI em http://127.0.0.1:8384 e Simulador em 127.0.0.1:8385)
./dist/tuxdrive daemon

# Conectar conta no Simulador Local via CLI
./dist/tuxdrive accounts add-simulator --email julian@simulador.local

# Ver status, disparar sync e gerenciar conflitos
./dist/tuxdrive status
./dist/tuxdrive sync
./dist/tuxdrive conflicts list
./dist/tuxdrive conflicts resolve-all --resolution keep_both

# Alterar diretório local de uma conta já conectada
./dist/tuxdrive accounts set-path <accountId> --path ~/NovoTuxDrive --mode move
```

## Acesso em Servidor Remoto (Headless / VPS)
Por padrão, o TuxDrive escuta apenas em `127.0.0.1:8384`. Em servidores remotos, você tem duas opções:
1. **Túnel SSH (mais simples, sem expor porta):**
   ```bash
   ssh -L 8384:127.0.0.1:8384 usuario@seu-servidor
   ```
   Depois abra `http://127.0.0.1:8384` no seu navegador local.
2. **Acesso remoto protegido por senha:**
   ```bash
   tuxdrive config set-remote --enable --listen 0.0.0.0:8384 --password "SuaSenhaForte"
   systemctl --user restart tuxdrive.service
   ```
   Para conectar o Google Drive via terminal SSH sem navegador no servidor:
   ```bash
   tuxdrive accounts add-google --headless
   ```

## Instalação Linux
- **Modo usuário (sem `sudo`):** `./packaging/install.sh --user`
- **Pacote Debian/Ubuntu (`.deb`):** `make package-deb` gera `dist/tuxdrive_1.0.0_amd64.deb`
- **Serviço systemd:** `tuxdrive service install`

## Licença
MIT — veja [LICENSE](LICENSE).
