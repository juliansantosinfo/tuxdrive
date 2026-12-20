# TuxDrive - Especificação de Experiência do Usuário (UX_SPEC)

**Versão Alvo:** `1.0.0`  
**Painel Web Local:** `http://127.0.0.1:58384`  
**Público-alvo:** Usuários Linux de desktop e servidores (iniciantes e avançados), em **Português (PT-BR)** claro e sem jargões.  
**Referências obrigatórias:** `docs/ARCHITECTURE.md` e `docs/API_CONTRACT.md` (todos os campos e rotas aqui citados seguem exatamente o contrato v1).

---

## 1. Princípios de UX do TuxDrive

1. **Zero perda silenciosa (Confiança):** o usuário nunca deve se perguntar "onde foi parar meu arquivo?". Conflitos preservam os dois arquivos; remoções em massa pausam a sincronização antes de tocar na nuvem; pastas desmarcadas perguntam o que fazer com a cópia local.
2. **Linguagem humana, sem tecnês:** termos técnicos só aparecem quando necessários e sempre traduzidos em poucas palavras (ex.: *Client ID* = "chave gratuita de acesso do Google para evitar bloqueios").
3. **Resolução rápida em lote:** ações repetitivas (como conflitos ou regras `.driveignore`) oferecem botões em 1 clique e resolução em lote.
4. **Feedback vivo, nunca ruidoso:** atualizações em tempo real chegam via SSE (`GET /api/v1/events`) com microindicadores discretos; alertas críticos só aparecem quando exigem decisão humana.

---

## 2. Arquitetura de Informação e Layout Principal

```text
+----------------------------------------------------------------------------------+
| [TuxDrive]  ● Tudo sincronizado (128 arquivos)   [Simulador v]  [Sincronizar]    |
+----------------------+-----------------------------------------------------------+
| CONTAS               |  [!] BANNER CRÍTICO (se status === "mass_delete_paused")  |
|                      |-----------------------------------------------------------|
| ● julian@simulador.. |  Abas da Conta:                                           |
|   Ativa • 10MB/15GB  |  [ Visão Geral / Pastas ]  [ Conflitos (1) ]              |
|   [====----------]   |  [ Atividades ]            [ Configurações ]              |
|                      |-----------------------------------------------------------|
| ○ trabalho@empresa.. |                                                           |
|   Pausada • 4.2GB    |  Área Principal de Conteúdo                               |
|                      |  (Selective Sync / Fila de Conflitos / Feed / Ajustes)    |
| [+ Adicionar Conta]  |                                                           |
|----------------------|                                                           |
| [Configurações Glob.]|                                                           |
+----------------------+-----------------------------------------------------------+
```

### 2.1 Barra Lateral Multi-Contas (`GET /api/v1/accounts`)
- **Lista de contas:** exibe avatar/inicial, `displayName`, `email`, badge de provedor (`Google` ou `Simulador`), barra de cota (`quotaUsedBytes / quotaTotalBytes`) e indicador de status.
- **Troca rápida:** clicar em uma conta atualiza o contexto da área principal (`selectedAccountId`) sem recarregar a página.
- **Mapeamento visual de status da conta (`account.status`):**

| `status` na API | Rótulo na UI | Cor / Ícone | Comportamento |
| :--- | :--- | :--- | :--- |
| `active` (idle) | **Ativa** | Verde / ponto sólido | Sincronização automática ligada |
| `active` (syncing via SSE) | **Sincronizando** | Azul / spinner discreto | Mostra item atual no topo |
| `paused` | **Pausada** | Neutro / ícone pausa | Botão rápido "Retomar" |
| `mass_delete_paused` | **Alerta de Deleção** | Vermelho / escudo | Exibe badge numérico + banner crítico |
| `reauth_required` / `error` | **Reautenticação** / **Erro** | Laranja/Vermelho / alerta | Exibe `lastError` e botão "Reconectar" |

- **Ações fixas na barra lateral:**
  - `+ Adicionar Conta` (abre jornada de Onboarding em modal).
  - `Configurações Globais` (abre ajustes gerais, OAuth Client ID e `.driveignore` global).

### 2.2 Cabeçalho Global em Tempo Real (`GET /api/v1/status` + SSE `/api/v1/events`)
- **Indicador de estado do daemon (`daemonState`):**
  - `idle`: `● Tudo sincronizado` + contagem `totalTrackedFiles`.
  - `syncing`: `↻ Sincronizando...` + nome do arquivo atual recebido pelo evento SSE `sync_progress` (`itemPath`).
  - `paused`: `⏸ Sincronização pausada`.
  - `attention_required`: `⚠ Atenção necessária` com pílulas clicáveis para `openConflicts` e `pendingDeleteApprovals` que levam direto à aba correspondente.
- **Ações da conta ativa no cabeçalho:** `Sincronizar agora` (`POST /api/v1/accounts/{id}/sync`) e `Pausar` / `Retomar` (`POST /pause` ou `POST /resume`).
- **Botão Rápido de Simulador / Demonstração:** visível quando `simulatorRunning === true` e a conta ativa é `provider === "simulator"` (ou no menu de demonstração):
  - Botão `Simular evento na nuvem ▾` com ações em 1 clique chamando `POST /api/v1/simulator/inject-remote-change`:
    1. **Criar/Editar arquivo na nuvem** (`operation: "upsert"` em `my_drive`) -> demonstra download ou geração de conflito ao vivo.
    2. **Criar Google Doc na nuvem** (`operation: "create_google_doc"`) -> demonstra conversão `.gdoc`/Office/PDF.
    3. **Apagar arquivo na nuvem** (`operation: "trash"`) -> demonstra proteção da lixeira local `.tuxdrive/trash/`.

---

## 3. Jornada de Onboarding e Conexão de Conta

Acionada automaticamente no **Estado Zero** (`totalAccounts === 0`) ou ao clicar em `+ Adicionar Conta`.

```mermaid
flowchart LR
    A["Escolha do Tipo de Conta"] --> B["Conta Google Real (OAuth2)"]
    A --> C["Simulador Local Drive v3"]
    B --> B1{"oauthConfigured?"}
    B1 -- "Não" --> B2["Passo rápido: colar Client ID do Google Cloud"]
    B2 --> B3["Salvar em PUT /api/v1/settings"]
    B1 -- "Sim" --> B4["Definir pasta local e modo Google Docs"]
    B3 --> B4
    B4 --> B5["POST /api/v1/auth/start -> Abrir authUrl"]
    B5 --> B6["Polling GET /api/v1/auth/sessions/{id}"]
    C --> C1["Definir nome, e-mail local, pasta e modo Docs"]
    C1 --> C2["POST /api/v1/auth/start (1 clique) -> Conectada"]
```

### 3.1 Opção A: Conta Google Real (`provider: "google"`)
- **Explicação simples do BYO Client ID:** se `oauthConfigured === false` (ou erro `MISSING_CLIENT_ID`), exibir card educativo em 3 passos curtos:
  1. Acesse o *Google Cloud Console* e ative a API do Google Drive.
  2. Crie uma credencial do tipo **App para computador (Desktop app)** e copie o **Client ID**.
  3. Cole abaixo para conectar com segurança (isso evita o erro `429` de limite compartilhado).
- Campo `Client ID` (e campo opcional recolhido `Client Secret` para projetos que exijam) salvos via `PUT /api/v1/settings`.
- Ao clicar em **Conectar com Google**:
  - Chama `POST /api/v1/auth/start` (`provider: "google"`, `localRootPath`, `googleDocsMode`).
  - Mostra estado "Aguardando autorização no navegador..." com link copiável de `authUrl` (caso o navegador não abra sozinho) e consulta `GET /api/v1/auth/sessions/{sessionId}` até `status === "completed"` ou `"failed"`.

### 3.2 Opção B: Simulador Local Drive v3 (`provider: "simulator"`)
- Cartão destacado para testes e demonstração sem precisar de conta Google:
  - Campos pré-preenchidos editáveis: `simulatorDisplayName` (ex.: `Julian Workspace`) e `simulatorEmail` (ex.: `julian@simulador.local`).
  - Botão **Conectar no Simulador (1 clique)** -> `POST /api/v1/auth/start` retorna `status: "completed"` imediatamente e já abre a conta pronta.

### 3.3 Preferências Iniciais (comuns às duas opções)
- **Pasta no computador (`localRootPath`):** padrão sugerido `~/TuxDrive/<nome-conta>` com nota clara: *"Seus arquivos do Drive ficarão salvos e acessíveis offline nesta pasta."*
- **Como tratar Documentos do Google (`googleDocsMode`):** seleção por cards simples:
  - `shortcut` (**Recomendado**): *Atalhos (`.gdoc`, `.gsheet`, `.gslides`)* — abre direto no navegador ao clicar.
  - `export_office`: *Exportar para Office (`.docx`, `.xlsx`, `.pptx`)* — abre no LibreOffice/OnlyOffice.
  - `export_pdf`: *Exportar como PDF (`.pdf`)* — cópia fixa para leitura e impressão.
  - `ignore`: *Não baixar* — ignora documentos nativos do Google Docs.

---

## 4. Selective Sync & Cloud Browser

Aba principal da conta selecionada. Combina navegação nas pastas da nuvem com escolha do que sincronizar no disco (`GET /api/v1/accounts/{id}/tree` e `PUT /api/v1/accounts/{id}/selective-sync`).

### 4.1 Seções e Controles
- **3 sub-abas claras:** `Meu Drive` (`section=my_drive`), `Compartilhados comigo` (`section=shared_with_me`) e `Drives Compartilhados` (`section=shared_drives`).
- Se a seção estiver desativada nas preferências da conta (`syncMyDrive`, `syncSharedWithMe`, `syncSharedDrives`), mostrar aviso claro com botão `Ativar sincronização desta seção` (`PATCH /api/v1/accounts/{id}`).
- **Breadcrumb** no topo da árvore (ex.: `Meu Drive > Projetos 2026`) e campo de filtro rápido local por nome.

### 4.2 Árvore Expansível e Badges
- Carregamento sob demanda ao expandir uma pasta (`parentId={driveFileId}`).
- Cada linha exibe:
  - Checkbox de seleção (`selected`) para pastas (com estado indeterminado visual se apenas subpastas estiverem marcadas).
  - Ícone de pasta, arquivo comum ou **Google Doc** (`isGoogleDoc: true`).
  - Nome, data de modificação (`modifiedTime`) e tamanho (`sizeBytes` quando arquivo).
  - **Badge de status (`syncState`):** `Sincronizado` (verde), `Pendente` (azul/neutro), `Conflito` (laranja), `Ignorado` (cinza).
  - Botão discreto `Abrir na web` (`webViewLink`, abre em nova aba).

### 4.3 Proteção ao Desmarcar Pastas
- Quando o usuário altera seleções, aparece barra inferior flutuante: `X alterações pendentes` + botões `Descartar` e `Aplicar Seleção`.
- Se alguma pasta foi **desmarcada** (`enabled: false`), abrir diálogo de confirmação antes de enviar `PUT /api/v1/accounts/{id}/selective-sync`:
  - **Opção 1 (Padrão):** *Manter arquivos já baixados no computador* (`removeUnselectedLocalCopies: false`) — apenas interrompe futuras sincronizações dessa pasta.
  - **Opção 2:** *Mover cópia local para a lixeira do TuxDrive (`.tuxdrive/trash`)* (`removeUnselectedLocalCopies: true`) — libera espaço no disco com segurança, sem apagar nada na nuvem.

---

## 5. Central de Resolução de Conflitos

Acessível pela aba `Conflitos` (com badge numérico de `openConflictsCount`). Consome `GET /api/v1/conflicts`, `POST /api/v1/conflicts/{id}/resolve` e `POST /api/v1/conflicts/resolve-all`.

### 5.1 Filtros e Ação em Lote (`Resolver Todos`)
- Filtro superior: `Abertos` (`status=open`, padrão), `Resolvidos` (`status=resolved`), `Todos` (`status=all`) + filtro por conta.
- **Barra de Resolução em Lote** (visível quando há `>= 2` conflitos abertos):
  - Seletor da estratégia: `Manter Ambos` (padrão), `Manter Versão Local` ou `Manter Versão da Nuvem`.
  - Botão `Resolver Todos (N)`.
  - Se a estratégia em lote for `keep_local` ou `keep_remote`, exibir confirmação curta explicando que as cópias substituídas vão para `.tuxdrive/trash/`.

### 5.2 Card de Conflito (Comparação Lado a Lado)
Cada conflito aberto exibe:
- **Cabeçalho:** caminho principal (`originalRelPath`), conta (`accountEmail`) e motivo traduzido em português claro:
  - `concurrent_edit`: *"Alterado no seu computador e na nuvem ao mesmo tempo."*
  - Demais motivos: exibir explicação legível correspondente (ex.: *"Apagado na nuvem enquanto você editava aqui"*).
- **Comparação lado a lado:**
  - **Sua versão (Computador):** caminho preservado (`conflictRelPath`), tamanho (`localSizeBytes` formatado) e última edição (`localModifiedAt`).
  - **Versão da Nuvem (Drive):** caminho original (`originalRelPath`), tamanho (`remoteSizeBytes` formatado) e última edição (`remoteModifiedAt`).
- **3 botões de ação em 1 clique:**
  1. `Manter Ambos` (`resolution: "keep_both"`): mantém os dois arquivos separados no computador e envia a cópia local como novo arquivo.
  2. `Manter Versão Local` (`resolution: "keep_local"`): usa a sua versão como principal e envia para a nuvem (a versão anterior vai para `.tuxdrive/trash/`).
  3. `Manter Versão da Nuvem` (`resolution: "keep_remote"`): mantém o arquivo da nuvem e move sua cópia conflitante para `.tuxdrive/trash/`.

---

## 6. Banner Crítico do Disjuntor Anti-Deleção em Massa

Exibido no topo da área principal sempre que a conta selecionada tiver `status === "mass_delete_paused"` (não pode ser fechado no "X" até o usuário decidir).

- **Tom:** calmo, direto e protetor (sem culpar o usuário).
- **Texto sugerido:**
  - Título: **Sincronização pausada por segurança**
  - Corpo: *"Detectamos que **{pendingDeletesCount} arquivos** foram removidos da sua pasta local. Para evitar que seus arquivos sumam do Google Drive por acidente, pausamos o envio dessas exclusões."*
- **Duas decisões claras (`POST /api/v1/accounts/{accountId}/approve-deletions`):**
  1. **Restaurar arquivos da nuvem** (botão primário, `action: "restore_from_remote"`): baixa os arquivos novamente para o computador e retoma a sincronização.
  2. **Confirmar envio à Lixeira do Drive** (botão secundário de alerta, `action: "approve_remote_trash"` — pede confirmação simples): envia esses itens para a Lixeira do Google Drive (nunca apaga em definitivo) e retoma a sincronização.

---

## 7. Histórico de Atividades e Configurações (`.driveignore`)

### 7.1 Histórico de Atividades em Tempo Real (`GET /api/v1/activity` + SSE)
- Feed cronológico (mais recente no topo) atualizado automaticamente pelo evento SSE `activity_added`.
- Filtro por conta (`accountId`).
- Cada linha mostra: ícone de severidade/ação (`upload`, `download`, `conflict`, `trash`, `error`), caminho do arquivo (`itemPath`), mensagem (`message`), volume transferido (`bytesTransferred` quando `> 0`) e horário relativo com tooltip de data/hora exata (`createdAt`).

### 7.2 Configurações Globais e da Conta
- **Configurações Globais (`GET/PUT /api/v1/settings`):**
  - *Desempenho e Rede:* intervalo de verificação (`syncIntervalSeconds`), transferências simultâneas (`maxConcurrentTransfers`), limite de velocidade (`bandwidthLimitKbps`, `0` = ilimitado).
  - *Segurança:* limite do disjuntor anti-deleção (`massDeleteThreshold`, padrão `25` arquivos), ativar/desativar notificações na área de trabalho (`desktopNotifications`).
  - *Credencial Google OAuth2:* campo `oauthClientId` e campo opcional `oauthClientSecret` (mostrando apenas status `Configurado` ou `Não configurado` conforme `hasOauthClientSecret`).
- **Regras `.driveignore` (Global em `settings.globalIgnorePatterns` e por Conta em `PATCH /api/v1/accounts/{id}` -> `accountIgnorePatterns`):**
  - Editor de texto simples (uma regra por linha) com explicação: *"Arquivos que combinam com estas regras ficam só no seu computador e não sobem para a nuvem."*
  - **Presets rápidos em 1 clique** (botões/chips que adicionam a linha se ainda não existir): `node_modules/**`, `.git/**`, `target/**`, `dist/**`, `*.tmp`, `.venv/**`.
- **Zona de perigo da conta:** botão `Desconectar conta` (`DELETE /api/v1/accounts/{id}?deleteLocalFiles=false`) com checkbox opcional *"Também apagar arquivos desta pasta no meu computador"* (desmarcado por padrão).

---

## 8. Interações Desktop Linux (Bandeja, Notificações, Nautilus/Dolphin)

| Integração | Comportamento Esperado |
| :--- | :--- |
| **Ícone na Bandeja (D-Bus SNI)** | Reflete `daemonState` (verde = tudo certo, azul = sincronizando, pausa = pausado, vermelho/alerta = conflito ou disjuntor). Menu: *Abrir Painel Web* (`http://127.0.0.1:58384`), *Pausar/Retomar tudo*, *Conflitos abertos (N)*. |
| **Notificações (`notify-send`)** | Respeita `desktopNotifications`. Dispara apenas para eventos relevantes: novo conflito (*"Conflito em orcamento.xlsx — escolha qual versão manter"*), disjuntor ativado (*"Sincronização pausada: N arquivos removidos localmente"*) e erro de login (*"Reconecte sua conta no TuxDrive"*). |
| **Nautilus / KDE Dolphin** | Menu de contexto consulta `GET /api/v1/files/lookup?path=...`: exibe status (`Sincronizado`, `Pendente`, `Não rastreado`) e oferece ações **Abrir no Google Drive** e **Copiar link do Drive** (`webViewLink`). |

---

## 9. Estados (Carregamento, Vazio, Erro), Microcopy e Acessibilidade (WCAG 2.1 AA)

### 9.1 Matriz de Estados por Tela
- **Carregamento:** skeletons leves nas listas (contas, árvore de pastas, conflitos, atividades); nunca bloquear a tela inteira em trocas de aba.
- **Estado Vazio (Empty States):**
  - *Sem contas:* tela de boas-vindas com as duas opções de Onboarding (Google Real e Simulador).
  - *Sem conflitos abertos:* `"Nenhum conflito pendente. Seus arquivos estão em harmonia entre o computador e a nuvem."`
  - *Sem atividades:* `"Nenhuma atividade registrada ainda. As próximas sincronizações aparecerão aqui ao vivo."`
  - *Pasta vazia na nuvem:* `"Esta pasta está vazia no Google Drive."`
- **Estado de Erro:** exibe `error.message` retornado pela API em alerta claro com botão `Tentar novamente` (ou `Reconectar conta` / `Configurar Client ID` conforme `error.code`). Se o daemon estiver inacessível, mostrar aviso amigável: *"O serviço TuxDrive parece parado. Execute `tuxdrive` ou reinicie o serviço para continuar."*

### 9.2 Requisitos Obrigatórios de Acessibilidade (WCAG 2.1 AA)
1. **Contraste:** mínimo `4.5:1` para textos normais e `3:1` para textos grandes, ícones informativos e bordas de inputs/controles. Nunca depender apenas de cor para status (sempre combinar cor + ícone + texto).
2. **Navegação por teclado:**
   - Todos os botões, abas (`role="tablist"` / `role="tab"`), checkboxes e links acessíveis via `Tab` / `Shift+Tab` com anel de foco visível (`focus-visible`).
   - Árvore do Selective Sync usando semântica `role="tree"` / `role="treeitem"` com suporte a setas (cima/baixo/esquerda/direita para expandir/recolher) e `Espaço` para marcar/desmarcar.
   - Modais prendem o foco (*focus trap*) e fecham com `Esc`.
3. **Leitores de tela e regiões vivas:**
   - Barra de status global e progresso SSE com `aria-live="polite"`.
   - Banner do disjuntor anti-deleção (`mass_delete_paused`) e mensagens de erro de formulário com `role="alert"` / `aria-live="assertive"`.
   - Rótulos explícitos (`<label>` / `aria-label`) em todos os campos, botões de ícone e barras de progresso (`role="progressbar"` com `aria-valuenow` e `aria-valuemax`).
