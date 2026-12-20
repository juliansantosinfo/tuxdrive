# TuxDrive - Arquitetura de Solução e Sistemas

**Produto:** TuxDrive (`tuxdrive`)  
**Licença:** MIT (Open-Source)  
**Repositório Compartilhado:** `/var/lib/openbot/OpenBot/Shared/tuxdrive`  
**Versão Alvo:** `1.0.0`

---

## 1. Visão Geral e Propósito

O Linux não possui cliente oficial nativo do Google Drive. Usuários precisam escolher entre o **Insync** (proprietário, cobrado por conta de e-mail conectada), ferramentas puramente de terminal como **rclone** (alta curva de configuração e ausência de resolução amigável de conflitos) ou wrappers GUI em estágio inicial sujeitos a bloqueio `429 Rate Limit Exceeded`.

O **TuxDrive** resolve essa lacuna com uma arquitetura enxuta em **Go** (binário único com frontend Web embarcado via `embed.FS`):
1. **Sincronização Bidirecional Real (Espelhamento Local)** com estado baseline de 3 vias em SQLite (WAL).
2. **Múltiplas Contas Simultâneas** sem limite por e-mail, cada uma mapeada para seu diretório local.
3. **Escopo Completo Estilo Insync:** `Meu Drive`, `Compartilhados comigo`, `Drives Compartilhados` (Google Workspace) e tratamento configurável de `Google Docs/Sheets/Slides` (atalhos `.gdoc`/`.gsheet`/`.gslides` ou exportação automática Office `.docx`/`.xlsx`/`.pptx` e `.pdf`).
4. **Selective Sync Granular:** escolha de pastas remotas para sincronizar localmente, navegando na árvore remota sob demanda.
5. **Segurança de Dados (Zero Perda Silenciosa):** política *Manter Ambos* com fila visual de conflitos, envio para Lixeira do Google Drive (nunca exclusão definitiva), lixeira local de segurança (`.tuxdrive/trash/`) e disjuntor contra deleção em massa (*Mass-Delete Circuit Breaker*).
6. **BYO Client ID + OAuth 2.0 PKCE Loopback + Simulador Local Drive v3:** elimina gargalo global de cota `429` e permite homologação/testes E2E 100% determinísticos sem depender de conta externa durante builds automatizados.
7. **Integração Completa Desktop & Headless Linux:** serviço `systemd --user`, regras `.driveignore`, notificações desktop (`notify-send`), ícone/companion de bandeja (D-Bus StatusNotifierItem com fallback gracioso), scripts de menu de contexto para **Nautilus** e **Dolphin**, CLI completa e pacote `.deb` + `install.sh`.

---

## 2. Diagrama de Arquitetura

```mermaid
flowchart TB
    subgraph Desktop["Ambiente Linux (Desktop & Servidor Headless)"]
        UI["Painel Web Local (SPA embarcada)\nhttp://127.0.0.1:58384"]
        CLI["CLI: tuxdrive status / sync / accounts / conflicts"]
        TRAY["Tray Companion (D-Bus SNI) & Notificações (notify-send)"]
        FM["Scripts Nautilus & Menu KDE Dolphin"]
        FS["Sistema de Arquivos Local\n~/TuxDrive/<conta>/{Meu Drive, Compartilhados comigo, Drives Compartilhados}"]
    end

    subgraph Daemon["TuxDrive Daemon (Go - Binário Único)"]
        API["API HTTP REST + SSE (/api/v1)\nHost/Origin Guard 127.0.0.1"]
        AUTH["OAuth2 PKCE S256 Loopback\n+ Cofre AES-256-GCM (0600)"]
        ENGINE["Orquestrador Multi-Conta\n& Máquina de Estados 3-Vias"]
        WATCH["Local Watcher (fsnotify + scanner periódico)\n+ Filtro .driveignore"]
        CONFLICT["Motor de Conflitos (Keep Both)\n+ Mass-Delete Circuit Breaker"]
        DB[("SQLite WAL\n~/.local/share/tuxdrive/state.db")]
        MOCK["Simulador Embutido Google Drive API v3\n(OAuth2 + Files + Changes + Shared Drives)"]
    end

    subgraph Cloud["Google Cloud"]
        GDRIVE["Google Drive REST API v3\n& Google OAuth2"]
    end

    UI <-->|"REST JSON + SSE"| API
    CLI <-->|"REST JSON"| API
    TRAY <-->|"REST JSON"| API
    FM -->|"tuxdrive file-info / share-link"| CLI
    API <--> ENGINE
    API <--> AUTH
    ENGINE <--> DB
    ENGINE <--> CONFLICT
    WATCH <-->|"Eventos & Checksums MD5"| FS
    WATCH --> ENGINE
    ENGINE <-->|"HTTPS HTTP/2 (Modo Google)"| GDRIVE
    ENGINE <-->|"HTTP Local (Modo Simulador)"| MOCK
```

---

## 3. Decisões Arquiteturais e Tradeoffs (Poteto-Mode)

| Decisão | Escolha Adotada | Alternativa Descartada | Tradeoff Explícito |
| :--- | :--- | :--- | :--- |
| **Linguagem Core** | **Go 1.27+** | Rust | Go entrega compilação rápida, goroutines nativas para I/O paralelo HTTP/2, `embed.FS` nativo e binário estático simples; consome ~15-30 MB de RAM a mais que Rust pelo GC, irrelevante frente ao ganho de simplicidade e velocidade de entrega. |
| **Banco de Estado** | **SQLite (modo WAL) Pure-Go (`modernc.org/sqlite`)** | BoltDB / JSON em disco / CGO SQLite | SQL relacional permite consultas rápidas por `drive_file_id`, `local_rel_path` e árvore de conflitos com transações ACID; `modernc.org/sqlite` evita problemas de cross-compile CGO mantendo 100% compatibilidade Linux `amd64`. |
| **Interface Gráfica** | **SPA Web Local servida pelo Daemon (`127.0.0.1:58384`) + Tray + CLI** | GTK4 nativo acoplado | Zero quebra em atualizações de `libc`/`libadwaita`, funciona igual em GNOME, KDE, XFCE, Wayland, X11 e via túnel SSH em servidores headless. |
| **Detecção de Conflitos** | **Baseline 3-Vias (`baseline_md5` + `remote_version` / `mtime`)** | Comparação simples de timestamp (`mtime`) | Relógios locais e remotos divergem; comparar ambos os lados contra o último estado sincronizado garante zero perda silenciosa de dados. |
| **Autenticação** | **BYO Client ID + PKCE Loopback + Cofre AES-256-GCM (`0600`)** | Client ID único hardcoded / token em texto puro | Exige 1 passo inicial de colar Client ID para contas reais (com guia passo a passo na UI), mas elimina bloqueios globais `429` e protege tokens em repouso mesmo em servidores sem GNOME Keyring. |

---

## 4. Estrutura de Diretórios e Fronteiras do Time

**Regra estrita de propriedade de pastas** (para zero conflito de edição entre agentes):

```text
/var/lib/openbot/OpenBot/Shared/tuxdrive/
├── LICENSE                          # [Dr. Arquiteto] MIT License
├── docs/
│   ├── ARCHITECTURE.md              # [Dr. Arquiteto] Este documento
│   ├── DATA_MODEL.sql               # [Dr. Arquiteto] Schema SQLite canônico
│   ├── API_CONTRACT.md              # [Dr. Arquiteto] Contrato REST + SSE byte-exato
│   ├── UX_SPEC.md                   # [Dr. UX] Jornadas, estados, microcopy PT-BR e WCAG
│   └── QA_REPORT.md                 # [Dr. QA] Relatório de auditoria e testes E2E
├── cmd/
│   └── tuxdrive/                    # [Dr. Backend] Entrypoint único (daemon, CLI, tray, mock)
├── internal/
│   ├── config/                      # [Dr. Backend] XDG paths e configurações
│   ├── store/                       # [Dr. Backend] SQLite WAL e repositórios
│   ├── crypto/                      # [Dr. Backend] Cofre AES-256-GCM (0600) para tokens OAuth
│   ├── auth/                        # [Dr. Backend] OAuth2 PKCE S256 + loopback callback
│   ├── drive/                       # [Dr. Backend] Cliente Google Drive v3 + Simulador Drive v3
│   ├── ignore/                      # [Dr. Backend] Parser e matcher .driveignore
│   ├── syncer/                      # [Dr. Backend] Motor 3-vias, watcher, conflitos, Google Docs, circuit breaker
│   ├── desktop/                     # [Dr. Backend] notify-send, D-Bus SNI tray, helpers Nautilus/Dolphin
│   ├── api/                         # [Dr. Backend] Servidor HTTP REST + SSE + static Web UI
│   └── webassets/                   # [Dr. Backend] embed.FS apontando para assets do frontend
├── web/                             # [Dr. Frontend] SPA moderna (React/TypeScript/Tailwind/Vite + testes E2E)
│   ├── package.json
│   ├── vite.config.ts
│   ├── src/
│   ├── tests/
│   └── dist/                        # Build estático consumido pelo binário Go
├── packaging/                       # [Dr. Backend] Empacotamento Linux
│   ├── systemd/tuxdrive.service
│   ├── desktop/tuxdrive.desktop
│   ├── icons/tuxdrive.svg
│   ├── nautilus/
│   ├── dolphin/
│   ├── deb/build-deb.sh
│   ├── install.sh
│   └── uninstall.sh
├── Makefile                         # [Dr. Backend] Targets: build, test, build-web, package-deb
└── dist/                            # [Dr. Backend] Artefatos finais compilados
    ├── tuxdrive
    ├── tuxdrive_1.0.0_amd64.deb
    └── SHA256SUMS
```

---

## 5. Toolchains em User-Space Compartilhado

O ambiente Linux local (`linuxserver`, Ubuntu `x86_64`) possui `gcc`, `g++`, `make`, `git`, `curl`, `xz`, `dpkg-deb`, `notify-send`, `gdbus` e `xdg-open` instalados globalmente, mas `go` e `node` devem ser instalados em user-space compartilhado (sem `sudo`) caso ainda não existam em `/var/lib/openbot/OpenBot/Shared/toolchains`:

- **Go SDK (`go1.27.5`):** `/var/lib/openbot/OpenBot/Shared/toolchains/go/bin`  
  Download oficial: `https://go.dev/dl/go1.27.5.linux-amd64.tar.gz`
- **Node.js LTS (`v26.15.1`):** `/var/lib/openbot/OpenBot/Shared/toolchains/node/bin`  
  Download oficial: `https://nodejs.org/dist/v26.15.1/node-v26.15.1-linux-x64.tar.xz`

Todos os scripts de build (`Makefile` e `packaging/deb/build-deb.sh`) devem incluir automaticamente `/var/lib/openbot/OpenBot/Shared/toolchains/go/bin` e `/var/lib/openbot/OpenBot/Shared/toolchains/node/bin` no `PATH` quando presentes.

---

## 6. Máquina de Estados do Motor de Sincronização (3-Vias)

### 6.1 Layout Local por Conta
Cada conta configurada possui `local_root_path` (ex.: `~/TuxDrive/pessoal@gmail.com/`):
- `Meu Drive/` -> raiz `My Drive` da conta.
- `Compartilhados comigo/` -> itens com `sharedWithMe=true` habilitados no Selective Sync.
- `Drives Compartilhados/<Nome do Drive>/` -> Shared Drives do Google Workspace habilitados no Selective Sync.
- `.tuxdrive/trash/` -> lixeira local de segurança para arquivos removidos remotamente (evita perda acidental irreversível).
- `.driveignore` -> regras locais de exclusão por conta (complementa `~/.config/tuxdrive/global.driveignore`).

### 6.2 Regras de Reconciliação por Ciclo
Para cada item rastreado:
1. **Novo arquivo local** (não ignorado por `.driveignore` e sem registro em `sync_items`):
   - Upload multipart/resumable para a pasta pai correspondente no Drive -> grava baseline (`md5`, `size`, `mtime`, `remote_version`).
2. **Novo arquivo remoto** (em pasta habilitada pelo Selective Sync e não ignorado por `.driveignore`):
   - Se `mimeType` for `application/vnd.google-apps.{document,spreadsheet,presentation}`:
     - Modo `shortcut`: gera arquivo `.gdoc` / `.gsheet` / `.gslides` JSON (`{"url": "...", "doc_id": "...", "title": "..."}`).
     - Modo `export_office`: exporta `.docx` / `.xlsx` / `.pptx` via `files.export`.
     - Modo `export_pdf`: exporta `.pdf` via `files.export`.
     - Modo `ignore`: ignora documentos nativos web.
   - Se arquivo binário/comum: baixa para arquivo temporário `.tuxdrive.tmp.*`, valida integridade e faz `rename` atômico -> grava baseline.
3. **Modificado apenas localmente** (`local_md5 != baseline_md5` e `remote_md5 == baseline_md5` / `remote_version == baseline_remote_version`):
   - `files.update` no Drive -> atualiza baseline.
4. **Modificado apenas remotamente** (`local_md5 == baseline_md5` e `remote_version != baseline_remote_version`):
   - Download atômico -> atualiza baseline.
5. **Conflito Real (modificado nos dois lados com conteúdos distintos)**:
   - Renomeia arquivo local para `<base> (Conflito Local <YYYY-MM-DD HH-MM-SS>)<ext>`.
   - Baixa versão remota para o caminho canônico `<base><ext>`.
   - Registra conflito em `conflicts` (`status = 'open'`) com caminhos de ambas as versões, emite evento SSE `conflict_created` e dispara notificação desktop.
6. **Excluído localmente** (existia no baseline e sumiu do disco; remoto inalterado):
   - Conta no lote de deleções do ciclo.
   - **Mass-Delete Circuit Breaker:** se `deleções_no_ciclo >= max_delete_threshold` (padrão: `25` arquivos, ou `>= 50%` quando a conta tem ao menos `10` itens sincronizados), **aborta as deleções**, muda `accounts.status = 'mass_delete_paused'`, grava pendência e alerta usuário na UI/CLI/notificação para aprovar (`POST /api/v1/accounts/{id}/approve-deletions` ou `restore`).
   - Caso dentro do limite seguro: envia `PATCH /files/{id}` com `{"trashed": true}` (Lixeira do Google Drive, nunca `DELETE` permanente) e remove de `sync_items`.
7. **Excluído ou movido para lixeira remotamente** (`removed: true` ou `trashed: true` em `changes.list`):
   - Se local inalterado: move cópia local para `.tuxdrive/trash/<timestamp>_<nome>` e remove de `sync_items`.
   - Se local foi editado desde o baseline: preserva arquivo local, cria registro em `conflicts` informando que o remoto foi excluído enquanto havia edição local!

### 6.3 Segurança Obrigatória
- **Prevenção de Path Traversal:** sanitizar nomes remotos do Google Drive (`..`, `/`, bytes nulos); verificar sempre que o caminho resolvido permanece estritamente dentro de `account.local_root_path` via `filepath.Rel` / `filepath.Clean`.
- **Proteção da API Local e Remota:** bind padrão exclusivo em `127.0.0.1:58384`; validar `Host` (`127.0.0.1` / `localhost`) e rejeitar `Origin` externo para impedir CSRF/DNS rebinding via sites abertos no navegador. Quando o **Modo Servidor Remoto** é ativado explicitamente (`remoteAccessEnabled = true`), o acesso não-loopback exige obrigatoriamente senha cifrada no cofre AES-256-GCM (cookie `HttpOnly` `tuxdrive_session` ou `Authorization: Bearer`), validação `Same-Origin` contra CSRF, lista opcional de hosts permitidos (`remoteAllowedHosts`) e proteção contra força bruta (`429`).
- **Permissões de Arquivos Sensíveis:** diretório de dados/chaves com `0700`, `master.key` e `state.db` com `0600`.

### 6.4 Operação em Servidor Remoto e Troca Segura de Diretório Local (`v1.1.0`)
- **Acesso ao Painel em Servidor Remoto:**
  1. **Túnel SSH (zero portas expostas):** `ssh -L 58384:127.0.0.1:58384 usuario@servidor` mantendo o daemon em `127.0.0.1:58384`.
  2. **Modo Remoto Nativo com Senha:** `tuxdrive config set-remote --enable --listen 0.0.0.0:58384 --password <SENHA>` (ou via *Configurações Globais* no painel Web), ideal para rede local, Tailscale/WireGuard ou Proxy Reverso HTTPS.
  3. **OAuth2 Google em Servidor Headless:** como credenciais Desktop App do Google redirecionam o navegador do cliente para `http://127.0.0.1:<porta>/oauth/callback`, o endpoint `POST /api/v1/auth/sessions/{sessionId}/complete` (e `tuxdrive accounts add-google --headless`) permite colar a URL de retorno `http://127.0.0.1:...` para concluir a troca PKCE no servidor remoto sem precisar encaminhar portas aleatórias.
- **Troca Segura de Diretório Local (`POST /api/v1/accounts/{id}/relocate`):**
  - Pausa o watcher `fsnotify` e adquire o mutex exclusivo da conta.
  - **Modo `move` (padrão):** move os arquivos atuais, `.driveignore` e `.tuxdrive/` (`os.Rename` instantâneo na mesma partição ou cópia verificada entre discos `EXDEV`), mantendo a baseline `sync_items` intacta sem novo download.
  - **Modo `fresh`:** preserva a pasta antiga intacta no disco, zera `sync_items` da conta no SQLite para impedir que a pasta nova vazia seja interpretada como exclusão em massa no Google Drive, cria a nova estrutura e baixa novamente da nuvem.
