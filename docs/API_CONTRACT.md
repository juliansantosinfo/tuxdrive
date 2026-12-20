# TuxDrive - Contrato Oficial de API REST + SSE (`v1`)

**Base URL Padrão do Daemon:** `http://127.0.0.1:8384`  
**Prefixo da API:** `/api/v1`  
**Frontend Estático:** servido em `/` (`index.html`, assets SPA com fallback para `index.html` em rotas não-`/api/`).

> **Regra para Dr. Backend, Dr. Frontend e Dr. QA:**  
> Todos os nomes de campos JSON (camelCase), métodos HTTP, rotas e códigos de status abaixo são **obrigatórios e imutáveis** sem revisão arquitetural. Erros sempre retornam HTTP `4xx`/`5xx` com `{"error": {"code": "STRING_CODE", "message": "Mensagem legível em português"}}`.

---

## 1. Saúde e Status Geral do Daemon

### `GET /api/v1/status`
Retorna estado global do daemon, resumo agregado de todas as contas e contadores rápidos para o header/tray/CLI.

**Response `200 OK`:**
```json
{
  "version": "1.0.0",
  "uptimeSeconds": 342,
  "daemonState": "idle",
  "simulatorRunning": true,
  "simulatorUrl": "http://127.0.0.1:8385",
  "oauthConfigured": true,
  "summary": {
    "totalAccounts": 2,
    "activeAccounts": 2,
    "syncingItems": 0,
    "openConflicts": 1,
    "pendingDeleteApprovals": 0,
    "totalTrackedFiles": 128
  }
}
```
- `daemonState`: `"idle" | "syncing" | "paused" | "attention_required"`
- `oauthConfigured`: `true` somente quando **ambos** `oauthClientId` e `oauthClientSecret` estiverem configurados (exigência obrigatória do Google Cloud OAuth2 Desktop/Web).

---

## 2. Configurações Globais, OAuth BYO Client ID e `.driveignore`

### `GET /api/v1/settings`
**Response `200 OK`:**
```json
{
  "oauthClientId": "123456-abc.apps.googleusercontent.com",
  "hasOauthClientSecret": false,
  "syncIntervalSeconds": 30,
  "maxConcurrentTransfers": 4,
  "massDeleteThreshold": 25,
  "desktopNotifications": true,
  "bandwidthLimitKbps": 0,
  "globalIgnorePatterns": ".tuxdrive/**\n*.swp\n*~\n.DS_Store\nThumbs.db"
}
```
*(Nota de segurança: `oauthClientSecret` nunca é retornado em leitura, apenas o booleano `hasOauthClientSecret`.)*

### `PUT /api/v1/settings`
Atualiza parcialmente ou integralmente as configurações globais.
**Request Body:**
```json
{
  "oauthClientId": "123456-abc.apps.googleusercontent.com",
  "oauthClientSecret": "",
  "syncIntervalSeconds": 30,
  "maxConcurrentTransfers": 4,
  "massDeleteThreshold": 25,
  "desktopNotifications": true,
  "bandwidthLimitKbps": 0,
  "globalIgnorePatterns": ".tuxdrive/**\nnode_modules/**\n.git/**"
}
```
**Response `200 OK`:** retorna o mesmo objeto de `GET /api/v1/settings`.

---

## 3. Autenticação OAuth 2.0 PKCE & Conexão de Contas (Google Real + Simulador)

### `POST /api/v1/auth/start`
Inicia fluxo OAuth 2.0 PKCE (`S256`) abrindo listener loopback temporário para Google Cloud, ou preparando login rápido com o Simulador Local Drive v3.

**Request Body:**
```json
{
  "provider": "google",
  "localRootPath": "~/TuxDrive/pessoal",
  "googleDocsMode": "shortcut",
  "oauthClientId": "",
  "oauthClientSecret": "",
  "simulatorEmail": "",
  "simulatorDisplayName": "",
  "openBrowser": false
}
```
- `localRootPath`: aceita `~/` (expandido no backend para o diretório `$HOME` real do usuário).
- `oauthClientId` / `oauthClientSecret`: opcionais inline; quando enviados não-vazios, o backend salva automaticamente em `app_settings` (criptografando o secret) antes de validar e iniciar o fluxo OAuth.
- `provider`: `"google" | "simulator"`
  - Se `"google"` e `oauthClientId` estiver vazio, retorna `400 Bad Request` (`{"error": {"code": "MISSING_CLIENT_ID", "message": "Configure o Client ID OAuth2 do Google Cloud antes de conectar uma conta Google real."}}`).
  - Se `"google"` e `oauthClientSecret` não estiver salvo nem enviado, retorna `400 Bad Request` (`{"error": {"code": "MISSING_CLIENT_SECRET", "message": "O Google Cloud exige também o Client Secret (GOCSPX-...) da sua credencial Desktop App. Cole o Client Secret ou importe o arquivo JSON baixado do Google Cloud Console."}}`).
  - Se `"simulator"`, conecta imediatamente uma conta no Simulador Local Drive v3 (usando `simulatorEmail` ex.: `"julian@simulador.local"` e `simulatorDisplayName` ex.: `"Julian Workspace"`), cria a estrutura inicial local (`Meu Drive`, `Compartilhados comigo`, `Drives Compartilhados`) e já retorna `status: "completed"` com `account` criado!

**Response `200 OK` (quando `provider = "google"` aguardando navegador):**
```json
{
  "sessionId": "auth_9f8e7d6c",
  "status": "pending_browser",
  "authUrl": "https://accounts.google.com/o/oauth2/v2/auth?client_id=...",
  "callbackUrl": "http://127.0.0.1:43125/oauth/callback",
  "account": null
}
```

**Response `200 OK` (quando `provider = "simulator"` concluído instantaneamente):**
```json
{
  "sessionId": "auth_sim_01",
  "status": "completed",
  "authUrl": "",
  "callbackUrl": "",
  "account": {
    "id": "acc_01",
    "email": "julian@simulador.local",
    "displayName": "Julian Santos",
    "avatarUrl": "",
    "provider": "simulator",
    "localRootPath": "/var/lib/openbot/TuxDrive/julian",
    "status": "active",
    "lastError": "",
    "googleDocsMode": "shortcut",
    "syncMyDrive": true,
    "syncSharedWithMe": true,
    "syncSharedDrives": true,
    "quotaUsedBytes": 10485760,
    "quotaTotalBytes": 16106127360,
    "trackedFilesCount": 0,
    "openConflictsCount": 0,
    "pendingDeletesCount": 0,
    "lastSyncedAt": ""
  }
}
```

### `GET /api/v1/auth/sessions/{sessionId}`
Consulta progresso de uma sessão OAuth2 PKCE iniciada no navegador.
**Response `200 OK`:**
```json
{
  "sessionId": "auth_9f8e7d6c",
  "status": "pending_browser",
  "error": "",
  "account": null
}
```
- `status`: `"pending_browser" | "completed" | "failed"`

---

## 4. Gerenciamento de Contas (Multi-Account)

### `GET /api/v1/accounts`
**Response `200 OK`:**
```json
{
  "accounts": [
    {
      "id": "acc_01",
      "email": "julian@simulador.local",
      "displayName": "Julian Santos",
      "avatarUrl": "",
      "provider": "simulator",
      "localRootPath": "/var/lib/openbot/TuxDrive/julian",
      "status": "active",
      "lastError": "",
      "googleDocsMode": "shortcut",
      "syncMyDrive": true,
      "syncSharedWithMe": true,
      "syncSharedDrives": true,
      "quotaUsedBytes": 10485760,
      "quotaTotalBytes": 16106127360,
      "trackedFilesCount": 42,
      "openConflictsCount": 1,
      "pendingDeletesCount": 0,
      "lastSyncedAt": "2026-12-20T06:15:00Z"
    }
  ]
}
```

### `PATCH /api/v1/accounts/{accountId}`
Atualiza preferências da conta (`googleDocsMode`, `syncMyDrive`, `syncSharedWithMe`, `syncSharedDrives`) e/ou regras `.driveignore` locais da conta.
**Request Body:**
```json
{
  "googleDocsMode": "export_office",
  "syncMyDrive": true,
  "syncSharedWithMe": true,
  "syncSharedDrives": true,
  "accountIgnorePatterns": "*.tmp\nbuild/**"
}
```
**Response `200 OK`:** objeto `account` atualizado + `"accountIgnorePatterns"`.

### `GET /api/v1/accounts/{accountId}`
Retorna o objeto `account` completo incluindo `"accountIgnorePatterns"` (conteúdo atual de `<localRootPath>/.driveignore`).

### `POST /api/v1/accounts/{accountId}/sync`
Dispara ciclo imediato de reconciliação bidirecional na conta.  
**Response `202 Accepted`:** `{"status": "sync_triggered", "accountId": "acc_01"}`

### `POST /api/v1/accounts/{accountId}/pause`
Pausa sincronização da conta.  
**Response `200 OK`:** objeto `account` com `status: "paused"`.

### `POST /api/v1/accounts/{accountId}/resume`
Retoma sincronização da conta.  
**Response `200 OK`:** objeto `account` com `status: "active"`.

### `POST /api/v1/accounts/{accountId}/approve-deletions`
Usado quando o **Mass-Delete Circuit Breaker** pausou a conta (`status: "mass_delete_paused"`).
**Request Body:**
```json
{
  "action": "approve_remote_trash"
}
```
- `action`: `"approve_remote_trash"` (envia os itens deletados localmente para a Lixeira do Drive e retoma sync) | `"restore_from_remote"` (baixa novamente da nuvem os arquivos apagados localmente e retoma sync).  
**Response `200 OK`:** objeto `account` atualizado.

### `DELETE /api/v1/accounts/{accountId}?deleteLocalFiles=false`
Desconecta a conta do TuxDrive e apaga seus tokens criptografados do banco (por padrão **preserva** os arquivos locais no disco, salvo `deleteLocalFiles=true`).  
**Response `200 OK`:** `{"deleted": true, "accountId": "acc_01"}`

---

## 5. Selective Sync & Cloud Browser (Árvore de Pastas por Seção)

### `GET /api/v1/accounts/{accountId}/tree?section=my_drive&parentId=root`
Lista pastas (e resumo de arquivos) diretamente da nuvem/cache para o usuário marcar ou desmarcar quais pastas sincronizar localmente, além de permitir navegar estilo *Insync Cloud Browser*.
- `section`: `"my_drive" | "shared_with_me" | "shared_drives"`
- `parentId`: `"root"` (nível topo da seção) ou `driveFileId` de uma subpasta/Shared Drive.

**Response `200 OK`:**
```json
{
  "accountId": "acc_01",
  "section": "my_drive",
  "parentId": "root",
  "items": [
    {
      "driveFileId": "fld_projetos",
      "parentId": "root",
      "name": "Projetos 2026",
      "mimeType": "application/vnd.google-apps.folder",
      "isFolder": true,
      "isGoogleDoc": false,
      "sizeBytes": 0,
      "modifiedTime": "2026-12-20T05:00:00Z",
      "webViewLink": "https://drive.google.com/drive/folders/fld_projetos",
      "selected": true,
      "syncState": "synced",
      "localRelPath": "Meu Drive/Projetos 2026"
    }
  ]
}
```

### `PUT /api/v1/accounts/{accountId}/selective-sync`
Atualiza regras de Selective Sync para uma ou mais pastas remotas.
**Request Body:**
```json
{
  "rules": [
    {
      "section": "my_drive",
      "driveFolderId": "fld_arquivos_pesados",
      "remoteName": "Arquivos Pesados",
      "remotePath": "Meu Drive/Arquivos Pesados",
      "enabled": false
    }
  ],
  "removeUnselectedLocalCopies": false
}
```
- Se `removeUnselectedLocalCopies: true`, move as cópias locais das pastas desmarcadas para `.tuxdrive/trash/` e remove de `sync_items` (sem apagar nada na nuvem!).  
**Response `200 OK`:** `{"updated": 1, "rules": [...]}`

---

## 6. Fila de Conflitos e Resolução

### `GET /api/v1/conflicts?status=open&accountId=`
Lista conflitos (filtrável por `status=open|resolved|all` e `accountId` opcional).
**Response `200 OK`:**
```json
{
  "conflicts": [
    {
      "id": "cfl_01",
      "accountId": "acc_01",
      "accountEmail": "julian@simulador.local",
      "driveFileId": "file_orcamento",
      "originalRelPath": "Meu Drive/Financeiro/orcamento.xlsx",
      "conflictRelPath": "Meu Drive/Financeiro/orcamento (Conflito Local 2026-12-20 03-10-00).xlsx",
      "reason": "concurrent_edit",
      "localSizeBytes": 48200,
      "remoteSizeBytes": 51900,
      "localModifiedAt": "2026-12-20T06:09:50Z",
      "remoteModifiedAt": "2026-12-20T06:09:55Z",
      "status": "open",
      "resolution": "",
      "detectedAt": "2026-12-20T06:10:00Z",
      "resolvedAt": ""
    }
  ]
}
```

### `POST /api/v1/conflicts/{conflictId}/resolve`
Resolve um conflito específico.
**Request Body:**
```json
{
  "resolution": "keep_both"
}
```
- `"keep_both"`: mantém ambos os arquivos e marca o conflito como resolvido (a cópia renomeada passa a ser sincronizada como novo arquivo independente no Drive).
- `"keep_local"`: promove a cópia local conflitante (`conflictRelPath`) sobre o caminho original (`originalRelPath`), envia a versão anterior para `.tuxdrive/trash/`, faz upload da versão local para o `driveFileId` e marca como resolvido.
- `"keep_remote"`: mantém a versão remota já baixada em `originalRelPath`, move `conflictRelPath` para `.tuxdrive/trash/` e marca como resolvido.

**Response `200 OK`:** objeto `conflict` atualizado com `status: "resolved"`.

### `POST /api/v1/conflicts/resolve-all`
Aplica resolução em lote (resolve uma das maiores reclamações dos usuários do Insync em lotes grandes!).
**Request Body:**
```json
{
  "accountId": "acc_01",
  "resolution": "keep_both"
}
```
*(Se `accountId` for vazio `""`, aplica a todos os conflitos abertos.)*  
**Response `200 OK`:** `{"resolvedCount": 3}`

---

## 7. Histórico de Atividades e Consulta de Arquivo Local (Nautilus/Dolphin/CLI)

### `GET /api/v1/activity?limit=50&accountId=`
**Response `200 OK`:**
```json
{
  "items": [
    {
      "id": 12,
      "accountId": "acc_01",
      "accountEmail": "julian@simulador.local",
      "action": "upload",
      "severity": "success",
      "itemPath": "Meu Drive/proposta.pdf",
      "message": "Arquivo enviado para o Google Drive",
      "bytesTransferred": 245120,
      "createdAt": "2026-12-20T06:14:55Z"
    }
  ]
}
```

### `GET /api/v1/files/lookup?path=/caminho/absoluto/local`
Usado pelos scripts do Nautilus, Dolphin e CLI (`tuxdrive file-info`, `tuxdrive share-link`) para inspecionar o status e o link web de qualquer arquivo ou pasta local sincronizada.
**Response `200 OK`:**
```json
{
  "tracked": true,
  "accountId": "acc_01",
  "accountEmail": "julian@simulador.local",
  "driveFileId": "file_123",
  "localRelPath": "Meu Drive/proposta.pdf",
  "syncState": "synced",
  "webViewLink": "https://drive.google.com/file/d/file_123/view",
  "isGoogleDoc": false,
  "mimeType": "application/pdf"
}
```

---

## 8. Stream de Eventos em Tempo Real (SSE)

### `GET /api/v1/events`
Headers de resposta: `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `Connection: keep-alive`.

Formato padrão de evento:
```text
event: sync_update
data: {"type":"sync_progress","accountId":"acc_01","daemonState":"syncing","itemPath":"Meu Drive/foto.png","message":"Sincronizando foto.png","timestamp":"2026-12-20T06:15:01Z"}

```
Tipos de `type` no JSON de `data` (com `event: sync_update`):
- `"daemon_status"`
- `"sync_progress"`
- `"account_updated"`
- `"conflict_created"`
- `"conflict_resolved"`
- `"activity_added"`
- `"heartbeat"` (a cada 15s)

---

## 9. Endpoints de Controle do Simulador Embutido (Para Homologação, Demo na UI e Testes E2E)

Disponíveis quando o simulador local está ativo, permitindo testar edições remotas concorrentes, Shared Drives, "Compartilhados comigo" e Google Docs direto pela suíte E2E ou botão de demonstração:

### `POST /api/v1/simulator/inject-remote-change`
Simula uma alteração ocorrida diretamente na nuvem do Google Drive (como se outro colega editasse, criasse ou apagasse um arquivo na Web):
**Request Body:**
```json
{
  "accountEmail": "julian@simulador.local",
  "section": "my_drive",
  "sharedDriveName": "",
  "remoteRelPath": "Financeiro/orcamento.xlsx",
  "operation": "upsert",
  "mimeType": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  "content": "Planilha atualizada remotamente v2"
}
```
- `operation`: `"upsert" | "trash" | "create_google_doc"`
- `section`: `"my_drive" | "shared_with_me" | "shared_drives"`

**Response `200 OK`:**
```json
{
  "ok": true,
  "driveFileId": "sim_file_42",
  "newChangeToken": "18"
}
```
