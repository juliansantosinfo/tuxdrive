# TuxDrive — Laudo Técnico de QA (`QA_REPORT.md`)

**Data:** 2026-12-20  
**Revisor:** Dr. QA (`Revisor Técnico e Verificador`)  
**Projeto:** `/var/lib/openbot/OpenBot/Shared/tuxdrive`  
**Veredito:** **APROVADO**

---

## 1. Resumo Executivo

Todas as verificações contratuais, suítes automatizadas (Go + Race Detector e Vitest + Vite Build), execução E2E real do binário compilado `dist/tuxdrive`, validação de empacotamento Debian (`dist/tuxdrive_1.0.0_amd64.deb`), instalação rootless (`packaging/install.sh --user`) e auditoria de segurança foram executadas e **aprovadas sem falhas**.

---

## 2. Auditoria de Contrato de API (`API_CONTRACT.md` vs `internal/api/server.go` vs `web/src/`)

| Área | Rotas / Recursos Verificados | Resultado |
|---|---|---|
| Saúde e Status | `GET /api/v1/status` | Conforme (`version`, `uptimeSeconds`, `daemonState`, `simulatorRunning`, `simulatorUrl`, `oauthConfigured`, `summary`) |
| Configurações | `GET / PUT /api/v1/settings` | Conforme (`oauthClientId`, `hasOauthClientSecret`, `syncIntervalSeconds`, `maxConcurrentTransfers`, `massDeleteThreshold`, `desktopNotifications`, `bandwidthLimitKbps`, `globalIgnorePatterns`) |
| Autenticação | `POST /api/v1/auth/start`, `GET /api/v1/auth/sessions/{sessionId}` | Conforme (fluxo `simulator` imediato e `google` PKCE `S256`) |
| Contas | `GET /api/v1/accounts`, `GET / PATCH / DELETE /api/v1/accounts/{id}`, `POST /sync`, `/pause`, `/resume`, `/approve-deletions` | Conforme (`camelCase`, `deleteLocalFiles`, `accountIgnorePatterns`) |
| Selective Sync & Tree | `GET /api/v1/accounts/{id}/tree`, `PUT /api/v1/accounts/{id}/selective-sync` | Conforme (`my_drive`, `shared_with_me`, `shared_drives`, `removeUnselectedLocalCopies`) |
| Conflitos | `GET /api/v1/conflicts`, `POST /api/v1/conflicts/{id}/resolve`, `POST /api/v1/conflicts/resolve-all` | Conforme (`keep_both`, `keep_local`, `keep_remote`, resolução em lote) |
| Atividade & Lookup | `GET /api/v1/activity`, `GET /api/v1/files/lookup?path=...` | Conforme |
| SSE em Tempo Real | `GET /api/v1/events` | Conforme (`Content-Type: text/event-stream`, `event: sync_update`, evento inicial `daemon_status`) |
| Simulador Embutido | `POST /api/v1/simulator/inject-remote-change` | Conforme (`upsert`, `trash`, `create_google_doc`) |
| Frontend SPA Embarcado | `/`, `/assets/*.js`, `/assets/*.css`, fallback SPA e `/api/*` 404 | Conforme (`text/html`, MIME types JS/CSS corretos, fallback SPA para `index.html`, `404 NOT_FOUND` em JSON para `/api/v1/...`) |

---

## 3. Suítes de Testes Automatizados (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go Unit & Integration | `go test -count=1 -v ./...` | **PASS** (`internal/api`, `internal/crypto`, `internal/ignore`, `internal/syncer`) |
| Go Race Detector | `CGO_ENABLED=1 go test -race -count=1 ./...` | **PASS** (0 data races detectadas) |
| Frontend Tests | `cd web && npm test` (Vitest v3.2.7) | **PASS** (6/6 testes em `tests/App.test.tsx`) |
| Frontend Build | `cd web && npm run build` (`tsc -b && vite build`) | **PASS** (`dist/index.html`, CSS e JS gerados sem erros) |

---

## 4. Execução E2E Real (`dist/tuxdrive` em ambiente `/tmp/tuxdrive-qa-*` isolado)

- **Daemon isolado (`--listen`, `--sim-listen`, `--data-dir`, `--config-dir`):** Subiu e respondeu `200 OK` em `/api/v1/status`.
- **Multi-conta simultânea:** Duas contas (`qa1@simulador.local` em modo `shortcut` e `qa2@simulador.local` em modo `export_office`/`export_pdf`) conectadas e sincronizadas com criação automática de `Meu Drive/`, `Compartilhados comigo/` e `Drives Compartilhados/`.
- **Sincronização Bidirecional + Google Docs:**
  - Upload local (`qa-upload.txt`) detectado, sincronizado e confirmado via `GET /api/v1/files/lookup` (`tracked: true`, `syncState: "synced"`).
  - Download remoto via `POST /api/v1/simulator/inject-remote-change` (`qa-remoto.txt`) baixado com conteúdo íntegro.
  - Modos Google Docs validados: `.gdoc` (`shortcut`), `.docx` (`export_office`) e `.pdf` (`export_pdf`).
- **`.driveignore` & Selective Sync:**
  - Arquivo `nao-subir.ignored` ignorado conforme regra `*.ignored` da conta (`tracked: false`).
  - Desmarcar pasta `PastaPesada` com `removeUnselectedLocalCopies: true` removeu a cópia local para `.tuxdrive/trash/` preservando o item na árvore remota (`selected: false`).
- **Conflito 3-Vias + Resolução Individual e em Lote:**
  - Edição concorrente local + remota gerou cópia `(Conflito Local ...)` sem perda de dados e abriu registro em `GET /api/v1/conflicts`.
  - Resoluções validadas via `POST /api/v1/conflicts/{id}/resolve` (`keep_both`) e `POST /api/v1/conflicts/resolve-all` (`resolvedCount: 2`).
- **Disjuntor Anti-Deleção em Massa (`mass_delete_paused`):**
  - Com `massDeleteThreshold: 3`, a remoção local de 4 arquivos pausou a conta em `mass_delete_paused` sem apagar na nuvem.
  - `POST /approve-deletions` validado para `restore_from_remote` (restaurou os 4 arquivos localmente) e `approve_remote_trash` (retomou para `active`).
- **CLI & Integrações Linux:**
  - `tuxdrive status`, `accounts list`, `sync`, `conflicts list`, `file-info` e `share-link` executados com código de saída `0` contra o daemon isolado.
  - `bash -n` aprovado em `packaging/install.sh`, `packaging/uninstall.sh` e `packaging/nautilus/*`.
  - Instalação rootless `packaging/install.sh --user` validada em `HOME` temporário (`~/.local/bin/tuxdrive` e `~/.config/systemd/user/tuxdrive.service`).
  - `sha256sum -c dist/SHA256SUMS`: `tuxdrive: OK` e `tuxdrive_1.0.0_amd64.deb: OK`.
  - `dpkg-deb --info` e `dpkg-deb --contents` em `dist/tuxdrive_1.0.0_amd64.deb`: metadados e estrutura (`/usr/bin/tuxdrive`, systemd user unit, `.desktop`, ícone SVG, KIO/Nautilus) íntegros.

---

## 5. Auditoria de Segurança

| Controle | Verificação | Resultado |
|---|---|---|
| Permissões de arquivos sensíveis | `master.key` e `state.db` | `0600` em ambos |
| Criptografia de tokens | Leitura direta da tabela `accounts.token_ciphertext` no SQLite | Tokens armazenados cifrados (AES-256-GCM), sem texto puro |
| Redação de segredos na API | `GET /api/v1/settings` e `GET /api/v1/accounts` | Ausência de `oauthClientSecret`, `tokenCiphertext` e `apiBaseUrl` |
| CSRF / Origin & Host Guard | `Origin: https://evil.example.com` e `Host: evil.example.com` | Bloqueados com HTTP `403` (`FORBIDDEN_ORIGIN` / `FORBIDDEN_HOST`) |
| Path Traversal | Requisição `/../../etc/passwd` | Bloqueada sem vazamento de arquivo do sistema |

---

## 6. Veredito Final

**APROVADO** — Projeto TuxDrive v1.0.0 apto para entrega.

---

## 7. Homologação TuxDrive `v1.0.1` (OAuth2 `client_secret`, Expansão `~/` e Drive v3 Real)

**Data:** 2026-12-20  
**Commit Auditado:** `c26d04c` (`HEAD~1..HEAD`)  
**Veredito `v1.0.1`:** **APROVADO**

### 7.1. Suítes Automatizadas (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go + Race Detector | `CGO_ENABLED=1 go test -race -count=1 -v ./...` | **PASS** (`api`: `TestRESTEndpointsAndOriginGuard`, `TestOAuthSecretValidationInlineAndSyncCallback`; `crypto`; `ignore`; `syncer`: inclui `TestRealRootIDAndSharedWithMeExternalParent`) |
| Frontend Vitest | `cd web && npm test` | **PASS** (9/9 testes em `tests/App.test.tsx`, incluindo validação de `Client Secret`, importação JSON `installed` e badge de cofre) |
| Frontend Typecheck | `cd web && npx tsc -b --noEmit` | **PASS** (0 erros, sem alterar `web/dist`) |

### 7.2. Execução E2E Real do Binário `dist/tuxdrive` (`v1.0.1` em `/tmp/tuxdrive-qa-101-*`)

- **Versão & `oauthConfigured`:** `GET /api/v1/status` retornou `"version": "1.0.1"` e `"oauthConfigured": false` quando apenas `oauthClientId` estava salvo sem `oauthClientSecret`, mudando para `true` somente após salvar ambos.
- **Bloqueio `400 MISSING_CLIENT_SECRET`:** `POST /api/v1/auth/start` com `provider: "google"` sem `oauthClientSecret` falhou imediatamente com HTTP `400` e código `MISSING_CLIENT_SECRET` antes de iniciar fluxo de navegador.
- **Credenciais Inline & Criptografia no SQLite:** `POST /api/v1/auth/start` com `oauthClientId` + `oauthClientSecret` salvou ambos e iniciou `status: "pending_browser"`; leitura direta de `state.db` (`app_settings.oauth_client_secret_enc`) confirmou armazenamento cifrado (sem texto puro) e `GET /api/v1/settings` retornou `hasOauthClientSecret: true` sem expor o segredo.
- **Preservação em `PUT /api/v1/settings`:** envio de `oauthClientSecret: ""` preservou `hasOauthClientSecret: true` já salvo.
- **Expansão de `~/`:** criação de conta com `localRootPath: "~/TuxDrive/teste"` e `HOME` isolado expandiu para `<HOME>/TuxDrive/teste` no disco, sem criar diretório literal `~`.
- **Importação CLI `--json`:** `dist/tuxdrive config set-oauth --json <client_secret.json>` importou o formato `{"installed": {"client_id": ..., "client_secret": ...}}` do Google Cloud Console corretamente.

### 7.3. Revisão de Código (`internal/drive/client.go` & `internal/syncer/reconcile.go`) e Empacotamento

- **`internal/drive/client.go`:** `CreateFolder` e `UploadNewFile` omitem `driveId` quando `apiBase` aponta para `googleapis.com` e usam `driveID` em `parents` quando `parentID == ""`.
- **`internal/syncer/reconcile.go`:** `buildRemoteSnapshot` resolve `realRootID` via `client.GetFileMeta(ctx, "root")` (`isRootParent`) e trata itens `sharedWithMe` com parent externo ausente em `byID` como raiz de `Compartilhados comigo`.
- **Pacote `.deb` & Checksums:** `sha256sum -c dist/SHA256SUMS` (`tuxdrive: OK`, `tuxdrive_1.0.1_amd64.deb: OK`); `dpkg-deb --info` confirmou `Version: 1.0.1` e `dpkg-deb --contents` confirmou estrutura completa em `/usr/bin/tuxdrive`, `systemd/user`, `applications`, `icons` e `kio/nautilus`.

---

## 8. Homologação TuxDrive `v1.0.2` (Escopo OAuth Drive, Reconexão 1-Clique e Erros 403/401)

**Data:** 2026-12-20  
**Commit Auditado:** `967f210` (`HEAD~1..HEAD`)  
**Veredito `v1.0.2`:** **APROVADO**

### 8.1. Suítes Automatizadas (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go + Race Detector | `CGO_ENABLED=1 go test -race -count=1 -v ./...` | **PASS** (`api`: `TestOAuthSecretValidationInlineAndSyncCallback` com validação de callback sem/com escopo Drive e `include_granted_scopes=true`; `syncer`: `TestInsufficientScopeTransitionsToNeedsReauth`) |
| Frontend Vitest | `cd web && npm test` | **PASS** (10/10 testes em `tests/App.test.tsx`, incluindo tradução de `ACCESS_TOKEN_SCOPE_INSUFFICIENT` e abertura de `Reconectar` pré-preenchido) |
| Frontend Typecheck | `cd web && npx tsc -b --noEmit` | **PASS** (0 erros, sem alterar `web/dist`) |

### 8.2. Execução E2E Real do Binário `dist/tuxdrive` (`v1.0.2` em `/tmp/tuxdrive-qa-102-*`)

- **Versão & Assets Embarcados:** `./dist/tuxdrive version` retornou `tuxdrive 1.0.2`; `GET /api/v1/status` retornou `"version": "1.0.2"`; `/` serviu os novos assets `/assets/index-BgYAt2KT.js` (`javascript`) e `/assets/index-BwLcT7cn.css` (`text/css`).
- **Rejeição de Escopo Ausente no `/oauth/callback`:** `authUrl` incluiu `include_granted_scopes=true`; requisição ao `callbackUrl` com `scope=openid email profile` (sem `https://www.googleapis.com/auth/drive`) foi rejeitada sincronamente com HTTP `400` e mensagem em português (`Permissão do Google Drive não foi marcada...`), marcando a sessão como `failed`.
- **Transição `403 ACCESS_TOKEN_SCOPE_INSUFFICIENT` → `needs_reauth`:** conta apontada para servidor Drive simulado retornando `403 ACCESS_TOKEN_SCOPE_INSUFFICIENT` transitou automaticamente após `POST /api/v1/accounts/{id}/sync` para `status: "needs_reauth"` com `lastError` amigável em português (`Permissão insuficiente no Google Drive: clique em Reconectar...`).

### 8.3. Empacotamento e Checksums (`v1.0.2`)

- `sha256sum -c dist/SHA256SUMS`: `tuxdrive: OK`, `tuxdrive_1.0.2_amd64.deb: OK`.
- `dpkg-deb --info dist/tuxdrive_1.0.2_amd64.deb`: `Package: tuxdrive`, `Version: 1.0.2`, `Architecture: amd64`.
- `dpkg-deb --contents dist/tuxdrive_1.0.2_amd64.deb`: `/usr/bin/tuxdrive`, `systemd/user/tuxdrive.service`, `.desktop`, ícone SVG e integrações KIO/Nautilus íntegros.

---

## 9. Homologação TuxDrive `v1.1.0` (Modo Remoto Protegido, OAuth Manual & Realocação de Pasta)

**Data:** 2026-12-20  
**Commit Auditado:** `8aa95fb` (`HEAD~1..HEAD`)  
**Veredito `v1.1.0`:** **REPROVADO**

### 9.1. Falha Bloqueante Encontrada (Divergência de Contrato)

- **Divergência no payload de `POST /api/v1/accounts/{accountId}/relocate` (`newLocalRootPath` vs `localRootPath`):**
  - `docs/API_CONTRACT.md` (linha 278) e `web/src/types/api.ts` (linha 84, `RelocateAccountRequest`) definem e enviam o campo **`newLocalRootPath`**.
  - `internal/api/server.go` (linha 1152) decodifica **`localRootPath`** (`LocalRootPath string \`json:"localRootPath"\``), e `cmd/tuxdrive/main.go` (linha 280, `set-path`) também envia `"localRootPath"`.
  - **Reprodução E2E em `dist/tuxdrive` (`v1.1.0`):** `POST /api/v1/accounts/{id}/relocate` com `{"newLocalRootPath": "/tmp/.../dirB", "mode": "move"}` retornou **`400 Bad Request`**: `{"error":{"code":"INVALID_PATH","message":"Caminho inválido ou diretório crítico do sistema."}}`. Qualquer tentativa da UI Web React (`AccountSettingsTab.tsx` → `api.relocateAccount`) de realocar a pasta local falha em produção.
  - **Correção recomendada:** alinhar `internal/api/server.go` (linha 1152) e `cmd/tuxdrive/main.go` (linha 280) para usar `newLocalRootPath` conforme `docs/API_CONTRACT.md` e `web/src/types/api.ts` (opcionalmente aceitando `localRootPath` como fallback de retrocompatibilidade, se desejado) e atualizar `internal/api/server_test.go` para testar `newLocalRootPath`.

### 9.2. Demais Itens Verificados na `v1.1.0`

| Item | Resultado | Observação |
|---|---|---|
| Suíte Go (`CGO_ENABLED=1 go test -race -count=1 -v ./...`) | **PASS** | `TestRemotePanelAuthAndSettings`, `TestManualOAuthSessionComplete`, `TestRelocateAccountMoveFreshAndRejections` passaram |
| Suíte Frontend (`cd web && npm test && npx tsc -b --noEmit`) | **PASS** | 13/13 testes Vitest + `tsc` sem erros |
| `dist/tuxdrive version` & `GET /api/v1/status` | **PASS** | `1.1.0` |
| `tuxdrive config set-remote --enable --password ...` (offline) | **PASS** | Subiu automaticamente em `0.0.0.0:<porta>`, senha cifrada em `state.db` (`remote_password_enc`), nunca exposta em `GET /api/v1/settings` |
| Acesso Remoto (`X-Forwarded-For` externo) | **PASS** | `/` e `/api/v1/auth/panel-status` abertos; `/api/v1/status` retornou `401 PANEL_AUTH_REQUIRED`; `panel-login` emitiu cookie `tuxdrive_session`; `panel-logout` revogou; `Origin` externo bloqueado (`403 FORBIDDEN_ORIGIN`); 10 falhas dispararam `429 TOO_MANY_ATTEMPTS` |
| `POST /api/v1/auth/sessions/{id}/complete` | **PASS** | Rejeitou escopo incompleto (`400 MISSING_DRIVE_SCOPE`) e state inválido (`400 INVALID_OAUTH_STATE`) |
| `RelocateAccount` (`move` e `fresh` quando enviado `localRootPath`) | **PASS** | `move` preservou arquivos e `.driveignore` sem deletar no Drive; `fresh` preservou pasta anterior e baixou limpo na nova pasta; `DESTINATION_NOT_EMPTY` retornou `409` |
| Empacotamento (`dist/tuxdrive_1.1.0_amd64.deb` & `SHA256SUMS`) | **PASS** | `Version: 1.1.0`, checksums `OK` |

### 9.3. Revalidação `v1.1.0` Pós-Correção — Veredito Final: **APROVADO**

- **Correção Auditada:** `internal/api/server.go` (`newLocalRootPath` com fallback `localRootPath` e normalização `mode` vazio → `"move"`), `cmd/tuxdrive/main.go` (`set-path` enviando `newLocalRootPath`) e `internal/api/server_test.go` (`TestRelocateEndpointContract`).
- **Testes `internal/api`:** `CGO_ENABLED=1 go test -race -count=1 -v ./internal/api` — **PASS** (5/5 testes, incluindo `TestRelocateEndpointContract`).
- **Execução E2E Real em `dist/tuxdrive` (`v1.1.0`):**
  - `POST /api/v1/accounts/{id}/relocate` com `{"newLocalRootPath": "...", "mode": "move"}` retornou `200 OK`, moveu os arquivos e retornou `"mode": "move"`.
  - `POST /api/v1/accounts/{id}/relocate` omitindo `mode` (`{"newLocalRootPath": "..."}`) retornou `200 OK` com `"mode": "move"`.
  - `POST /api/v1/accounts/{id}/relocate` com `{"newLocalRootPath": "...", "mode": "fresh"}` retornou `200 OK`, preservou a pasta anterior intacta no disco e baixou os arquivos limpos na nova pasta.
  - CLI `tuxdrive accounts set-path --path ... --mode move <id>` retornou `200 OK` com `"newPath"` e `"mode": "move"` corretos.
- **Empacotamento & Checksums:** `sha256sum -c dist/SHA256SUMS` (`tuxdrive: OK`, `tuxdrive_1.1.0_amd64.deb: OK`) e `dpkg-deb --info dist/tuxdrive_1.1.0_amd64.deb` (`Version: 1.1.0`) validados.

---

## 10. Homologação TuxDrive `v1.2.0` (Modelo Híbrido OAuth2 + GitHub Actions Release)

**Data:** 2026-12-20  
**Veredito `v1.2.0`:** **APROVADO**

### 10.1. Revisão de Contrato, Workflow e Segurança

- **Contrato (`docs/API_CONTRACT.md` vs `internal/config/config.go`, `internal/store/models.go`, `internal/api/server.go`, `web/src/`):** Paridade completa para `builtinOauthAvailable`, `oauthSource` (`"custom" | "builtin" | "none"`), `oauthConfigured` (`oauthSource != "none"`) e `clearOauthClientSecret`.
- **Segurança & Segredos:** Nenhum segredo hardcoded no repositório; `BuiltinOAuthClientSecret` e `oauthClientSecret` nunca são expostos em `GET /api/v1/settings` ou `GET /api/v1/status`.
- **Workflow CI/CD (`.github/workflows/release.yml`):** YAML válido (`yaml.safe_load` OK); injeta `TUXDRIVE_OAUTH_CLIENT_ID` e `TUXDRIVE_OAUTH_CLIENT_SECRET` exclusivamente via `${{ secrets.* }}` no passo `make embed-web package-deb`, executa testes Go (`-race`) e Frontend, verifica `sha256sum -c SHA256SUMS` e `dpkg-deb --info` antes de publicar a Release.

### 10.2. Suítes Automatizadas (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go + Race Detector | `CGO_ENABLED=1 go test -race -count=1 -v ./...` | **PASS** (inclui `TestHybridBuiltinAndCustomOAuth` em `internal/api`) |
| Frontend Vitest | `cd web && npm test` | **PASS** (15/15 testes em `tests/App.test.tsx`, incluindo 1-clique com `builtinOauthAvailable` e botão `Voltar a usar credencial oficial`) |
| Frontend Typecheck | `cd web && npx tsc -b --noEmit` | **PASS** (0 erros, sem alterar `web/dist`) |

### 10.3. Execução E2E Real (Sem Secrets vs `-ldflags`)

- **Binário padrão (`dist/tuxdrive` sem secrets):**
  - `./dist/tuxdrive version` → `tuxdrive 1.2.0`.
  - `GET /api/v1/status` e `GET /api/v1/settings` → `oauthConfigured: false`, `builtinOauthAvailable: false`, `oauthSource: "none"`.
  - `POST /api/v1/auth/start` (`provider: "google"`) → `400 MISSING_CLIENT_ID`.
- **Build temporário com `-ldflags` (`/tmp/tuxdrive-builtin-test`):**
  - Compilado com `BuiltinOAuthClientID=test-builtin-id.apps.googleusercontent.com` e `BuiltinOAuthClientSecret=GOCSPX-test-secret`.
  - `GET /api/v1/status` e `GET /api/v1/settings` → `oauthConfigured: true`, `builtinOauthAvailable: true`, `oauthSource: "builtin"` e ausência total do secret na resposta.
  - `POST /api/v1/auth/start` (`provider: "google"`) → `pending_browser` usando `client_id=test-builtin-id.apps.googleusercontent.com`.
  - `PUT /api/v1/settings` com par customizado → `oauthSource: "custom"`; limpeza com `oauthClientId: ""` + `clearOauthClientSecret: true` → reverteu para `oauthSource: "builtin"`.

### 10.4. Empacotamento e Checksums (`v1.2.0`)

- `sha256sum -c dist/SHA256SUMS`: `tuxdrive: OK`, `tuxdrive_1.2.0_amd64.deb: OK`.
- `dpkg-deb --info dist/tuxdrive_1.2.0_amd64.deb`: `Package: tuxdrive`, `Version: 1.2.0`, `Architecture: amd64`.

---

## 11. Homologação TuxDrive `v1.3.0` (Cota Real Google Drive + Verificação de Espaço em Disco)

**Data:** 2026-12-20  
**Veredito `v1.3.0`:** **APROVADO**

### 11.1. Aderência ao Contrato (`docs/API_CONTRACT.md`)

- `POST /api/v1/accounts/{accountId}/refresh-quota`, `GET /api/v1/accounts/{accountId}/disk-check?path=...` e `GET /api/v1/system/disk-check?path=...` alinhados ao contrato (campos camelCase `resolvedPath`, `checkedPath`, `freeBytes`, `totalBytes`, `usedBytes`, `driveRequiredBytes`, `sufficient`, `status`, `message`).

### 11.2. Suítes Automatizadas (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go + Race Detector | `CGO_ENABLED=1 go test -race -count=1 -v ./...` | **PASS** (inclui `TestQuotaRefreshAndDiskCheckEndpoints` e `TestRefreshAccountQuotaAndCheckDiskSpace`) |
| Frontend Vitest | `cd web && npm test` | **PASS** (17/17 testes em `tests/App.test.tsx`, incluindo cota `300 GB / 5 TB`, `Atualizar cota` e alerta de espaço insuficiente) |
| Frontend Typecheck | `cd web && npx tsc -b --noEmit` | **PASS** (0 erros, sem alterar `web/dist`) |

### 11.3. Execução E2E Real do Binário `dist/tuxdrive` (`v1.3.0` em `/tmp/tuxdrive-qa-130-*`)

- **Versão:** `./dist/tuxdrive version` → `tuxdrive 1.3.0`; `GET /api/v1/status` → `"version": "1.3.0"`.
- **`GET /api/v1/system/disk-check?path=/tmp/subpasta-que-nao-existe-tuxdrive`:** `200 OK`, `checkedPath: "/tmp"`, `freeBytes > 0`, `totalBytes > 0`, `sufficient: true`, `status: "ok"`.
- **Cota imediata no `auth/start` (simulador):** `quotaTotalBytes: 16106127360` (`> 0`) já preenchido na resposta inicial.
- **`POST /api/v1/accounts/{id}/refresh-quota`:** `200 OK` com `quotaTotalBytes: 16106127360`.
- **`GET /api/v1/accounts/{id}/disk-check?path=/tmp/outra-pasta`:** `200 OK`, `checkedPath: "/tmp"`, `freeBytes > 0`, `totalBytes > 0`, `status: "ok"`.

### 11.4. Empacotamento e Checksums (`v1.3.0`)

- `sha256sum -c dist/SHA256SUMS`: `tuxdrive: OK`, `tuxdrive_1.3.0_amd64.deb: OK`.
- `dpkg-deb --info dist/tuxdrive_1.3.0_amd64.deb`: `Package: tuxdrive`, `Version: 1.3.0`, `Architecture: amd64`.

---

## 12. Homologação TuxDrive `v1.3.1` (Troca da Porta Padrão Web `8384` → `58384`)

**Data:** 2026-12-20  
**Veredito `v1.3.1`:** **APROVADO**

### 12.1. Varredura de Referências de Porta

- `grep -rnE '\b8384\b' --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=dist --exclude=QA_REPORT.md .`: **0 ocorrências** no código e na documentação ativa.
- `grep -rnE '\b8385\b' ...`: porta do simulador (`127.0.0.1:8385`) preservada em `internal/config/config.go`, `internal/drive/simulator.go`, `cmd/tuxdrive/main.go`, `docs/API_CONTRACT.md`, `README.md` e `web/tests/App.test.tsx`.

### 12.2. Suítes Automatizadas (Sem Cache)

| Suíte | Comando Executado | Resultado |
|---|---|---|
| Go + Race Detector | `CGO_ENABLED=1 go test -race -count=1 ./...` | **PASS** (`internal/api`, `internal/crypto`, `internal/ignore`, `internal/syncer`) |
| Frontend Vitest | `cd web && npm test` | **PASS** (17/17 testes em `tests/App.test.tsx`) |
| Frontend Typecheck | `cd web && npx tsc -b --noEmit` | **PASS** (0 erros) |

### 12.3. Smoke Test Real do Binário `dist/tuxdrive` (`v1.3.1`)

- Executado `dist/tuxdrive daemon` sem `--listen` em ambiente XDG isolado (`/tmp/tuxdrive-qa-131-*`):
  - Log do daemon: `TuxDrive daemon v1.3.1 ouvindo em http://127.0.0.1:58384` e `Simulador Local Drive v3 ativo em http://127.0.0.1:8385/drive/v3`.
  - `GET http://127.0.0.1:58384/api/v1/status`: `200 OK`, `"version":"1.3.1"`, `"simulatorRunning":true`, `"simulatorUrl":"http://127.0.0.1:8385"`.
  - `GET http://127.0.0.1:58384/`: `HTTP/1.1 200 OK` (`text/html; charset=utf-8`).

### 12.4. Empacotamento e Checksums (`v1.3.1`)

- `(cd dist && sha256sum -c SHA256SUMS)`: `tuxdrive: OK`, `tuxdrive_1.3.1_amd64.deb: OK`.
- `dpkg-deb --info dist/tuxdrive_1.3.1_amd64.deb`: `Package: tuxdrive`, `Version: 1.3.1`, `Architecture: amd64`.
