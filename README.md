# TuxDrive

Sincronizador bidirecional **Google Drive para Linux** em Go (`v1.2.0`, open-source, licença MIT).

---

## Recursos Principais

- **Sincronização Bidirecional 3-Vias:** estado baseline em SQLite (WAL) com detecção real de conflitos (*Manter Ambos*).
- **Múltiplas Contas Simultâneas:** sem limite por e-mail (`Meu Drive`, `Compartilhados comigo`, `Drives Compartilhados`).
- **Google Docs / Sheets / Slides:** escolha por conta entre atalhos (`.gdoc`/`.gsheet`/`.gslides`), exportação Office (`.docx`/`.xlsx`/`.pptx`), `.pdf` ou ignorar.
- **Selective Sync Granular:** selecione exatamente quais pastas remotas sincronizar localmente.
- **Segurança em Primeiro Lugar:**
  - Cofre `AES-256-GCM` (`0600`) para tokens OAuth2 e senha do painel remoto.
  - OAuth 2.0 PKCE (`S256`) híbrido (credencial oficial embutida nos releases ou BYO Client ID próprio) e listener loopback local.
  - Disjuntor de exclusão em massa (*Mass-Delete Circuit Breaker*) + lixeira local (`.tuxdrive/trash/`) + envio apenas para a Lixeira do Google Drive.
  - Proteção contra *Path Traversal* e validação `Host`/`Origin` na API local (`127.0.0.1:58384`), além de autenticação por cookie `HttpOnly` e proteção contra força bruta no modo remoto.
- **Simulador Local Google Drive v3:** embutido no binário para demonstração e testes determinísticos sem depender de conta externa.
- **Integração Linux:** `systemd --user`, `.driveignore`, notificações `notify-send`, bandeja (`tray`), scripts para Nautilus e menu de contexto para KDE Dolphin.

---

## Uso Rápido

```bash
# Compilar e rodar testes
make test
make build

# Iniciar daemon (API/UI em http://127.0.0.1:58384 e Simulador em 127.0.0.1:8385)
./dist/tuxdrive daemon

# Conectar conta no Simulador Local via CLI
./dist/tuxdrive accounts add-simulator --email julian@simulador.local

# Conectar conta Google real (abre navegador local)
./dist/tuxdrive accounts add-google

# Ver status, disparar sync e gerenciar conflitos
./dist/tuxdrive status
./dist/tuxdrive sync
./dist/tuxdrive conflicts list
./dist/tuxdrive conflicts resolve-all --resolution keep_both
```

---

## Conectar com Google (Modelo Híbrido OAuth2)

| Modo | Como funciona | Para quem é |
| :--- | :--- | :--- |
| **Release oficial (1 clique)** | Os binários oficiais do GitHub já trazem credenciais Google OAuth2 embutidas no build. Basta clicar em **Conectar com Google** no painel Web (ou rodar `tuxdrive accounts add-google`). Durante a fase beta, caso apareça a tela *"App não verificado"*, clique em **Avançado → Ir para TuxDrive**. | Usuários finais que baixam o binário ou `.deb` oficial. |
| **Credencial própria (BYO JSON)** | Importe o JSON do Google Cloud (ou informe `Client ID` e `Client Secret`) em **Configurações Globais** ou via `tuxdrive config set-oauth`. A credencial própria tem prioridade sobre a oficial embutida, e você pode voltar para a credencial oficial em **Configurações Globais**. | Usuários avançados ou quem compila do código-fonte sem segredos embutidos. |

---

## Acesso Seguro em Servidor Remoto (Headless / VPS)

Por padrão, o TuxDrive escuta apenas em `127.0.0.1:58384`. Para administrar o painel Web em um servidor remoto, escolha uma das duas opções:

### Opção A — Túnel SSH (zero portas expostas, funciona sempre)

Mantenha o daemon escutando apenas localmente e encaminhe a porta via SSH:

```bash
ssh -L 58384:127.0.0.1:58384 usuario@ip-do-servidor
```

Depois, abra `http://127.0.0.1:58384` no navegador da sua máquina local.

### Opção B — Acesso Direto pela Rede com Senha Obrigatória

Recomendado para uso em **Tailscale / WireGuard**, rede privada ou atrás de **Proxy Reverso HTTPS**:

```bash
# Ativa o modo remoto com senha obrigatória (mínimo 6 caracteres)
tuxdrive config set-remote --enable --listen 0.0.0.0:58384 --password SUA_SENHA

# Reinicie o serviço para aplicar o novo endereço de escuta
systemctl --user restart tuxdrive.service
```

> Você também pode ativar e configurar o modo remoto pela interface Web em **Configurações Globais** (reiniciando o serviço em seguida quando alterar o endereço de escuta). Para desativar via CLI: `tuxdrive config set-remote --disable`.

### Login Google OAuth2 em Servidor Sem Navegador (Headless)

Como o OAuth2 Desktop App do Google redireciona o navegador para `http://127.0.0.1:<porta>/oauth/callback`, em servidores sem interface gráfica você pode concluir o login de duas formas:

- **Pelo Painel Web:** inicie a conexão da conta Google, abra a URL de autorização no navegador do seu computador e, após o redirecionamento, cole a URL completa (`http://127.0.0.1:.../oauth/callback?code=...&state=...`) no campo de conclusão manual do painel.
- **Pela CLI:** execute o comando abaixo e siga o prompt interativo para colar a URL de retorno:
  ```bash
  tuxdrive accounts add-google --headless
  ```

---

## Troca Segura do Diretório Local (`localRootPath`)

Você pode mover a pasta local de uma conta já conectada sem perder dados nem quebrar a sincronização:

- **Pelo Painel Web:** acesse a aba **Configurações** da conta e clique em **Alterar Pasta Local...**.
- **Pela CLI:**
  ```bash
  tuxdrive accounts set-path <accountId> --path /novo/caminho --mode move|fresh
  ```

| Modo | Comportamento | Quando usar |
| :--- | :--- | :--- |
| **`move`** *(padrão recomendado)* | Pausa o watcher, move os arquivos atuais, `.driveignore` e `.tuxdrive/` para o novo caminho (inclusive entre discos diferentes) e mantém a baseline intacta, **sem re-download**. | Quando você quer apenas mudar a pasta de lugar ou de disco sem baixar tudo novamente. |
| **`fresh`** | Mantém a pasta antiga intacta no disco, zera o catálogo local (`sync_items`) **sem apagar nada no Google Drive**, cria a nova estrutura e baixa tudo limpo no novo diretório. | Quando você quer recomeçar do zero em um novo diretório preservando a cópia antiga como backup local. |

---

## Instalação Linux

- **Modo usuário (sem `sudo`):** `./packaging/install.sh --user`
- **Pacote Debian/Ubuntu (`.deb`):** `make package-deb` gera `dist/tuxdrive_1.2.0_amd64.deb`
- **Serviço systemd:** `tuxdrive service install`

---

## Publicação de Releases (Mantenedores)

O workflow [release.yml](.github/workflows/release.yml) automatiza testes, empacotamento e publicação no GitHub Releases:

1. No repositório GitHub, cadastre os dois *Repository Secrets*: `TUXDRIVE_OAUTH_CLIENT_ID` e `TUXDRIVE_OAUTH_CLIENT_SECRET`.
2. Crie e envie uma tag `v*` (ex.: `git tag v1.2.0 && git push origin v1.2.0`) ou dispare manualmente via `workflow_dispatch`.
3. O pipeline executa `npm test` (Web) e `go test -race` (Go), injeta os segredos no binário via `-ldflags`, valida `SHA256SUMS` e publica `dist/tuxdrive`, `dist/tuxdrive_<versao>_amd64.deb` e `dist/SHA256SUMS` no GitHub Releases.

Para compilar localmente já com as credenciais embutidas:

```bash
TUXDRIVE_OAUTH_CLIENT_ID=... TUXDRIVE_OAUTH_CLIENT_SECRET=... make all
```

---

## Documentação Técnica

- [Arquitetura do Sistema](docs/ARCHITECTURE.md)
- [Contrato da API REST + SSE](docs/API_CONTRACT.md)

## Licença

MIT — veja [LICENSE](LICENSE).
