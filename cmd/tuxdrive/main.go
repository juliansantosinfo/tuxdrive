package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tuxdrive/tuxdrive/internal/api"
	"github.com/tuxdrive/tuxdrive/internal/config"
	"github.com/tuxdrive/tuxdrive/internal/crypto"
	"github.com/tuxdrive/tuxdrive/internal/desktop"
	"github.com/tuxdrive/tuxdrive/internal/drive"
	"github.com/tuxdrive/tuxdrive/internal/store"
	"github.com/tuxdrive/tuxdrive/internal/syncer"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	apiBase := strings.TrimRight(os.Getenv("TUXDRIVE_API_URL"), "/")
	if apiBase == "" {
		apiBase = "http://" + config.DefaultListenAddr
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "version", "--version", "-v":
		fmt.Printf("tuxdrive %s\n", config.Version)
	case "help", "--help", "-h":
		printUsage()
	case "daemon":
		runDaemon(args)
	case "status":
		runStatus(apiBase)
	case "accounts":
		runAccounts(apiBase, args)
	case "sync":
		runSync(apiBase, args)
	case "conflicts":
		runConflicts(apiBase, args)
	case "config":
		runConfig(apiBase, args)
	case "file-info":
		runFileInfo(apiBase, args)
	case "share-link":
		runShareLink(apiBase, args)
	case "open-web":
		runOpenWeb(apiBase, args)
	case "tray":
		runTray(apiBase)
	case "service":
		runService(args)
	default:
		fmt.Fprintf(os.Stderr, "Comando desconhecido: %s\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`TuxDrive - Sincronizador Google Drive para Linux (v` + config.Version + `)

Uso:
  tuxdrive daemon [--listen 127.0.0.1:58384] [--sim-listen 127.0.0.1:8385] [--no-simulator] [--web-dir DIR]
  tuxdrive status
  tuxdrive accounts <list|add-simulator|add-google|pause|resume|remove|approve-deletions|set-path> [opções]
  tuxdrive sync [accountId]
  tuxdrive conflicts <list|resolve|resolve-all> [opções]
  tuxdrive config <show|set-oauth|set-remote> [opções]
  tuxdrive file-info <caminho>
  tuxdrive share-link <caminho>
  tuxdrive open-web <caminho-ou-url>
  tuxdrive tray
  tuxdrive service <install|uninstall|status>`)
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	listenAddr := fs.String("listen", config.DefaultListenAddr, "Endereço HTTP da API/UI")
	simAddr := fs.String("sim-listen", config.DefaultSimAddr, "Endereço do Simulador Drive v3")
	noSim := fs.Bool("no-simulator", false, "Desabilita o simulador local Drive v3")
	webDir := fs.String("web-dir", "", "Diretório externo com build web (opcional)")
	cfgDir := fs.String("config-dir", "", "Override do diretório de configuração")
	dataDir := fs.String("data-dir", "", "Override do diretório de dados")
	_ = fs.Parse(args)

	paths, err := config.ResolvePaths(*cfgDir, *dataDir)
	must(err)

	vault, err := crypto.OpenVault(paths.MasterKeyPath)
	must(err)

	st, err := store.Open(paths.DBPath)
	must(err)
	defer st.Close()

	listenExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "listen" {
			listenExplicit = true
		}
	})
	effectiveListen := *listenAddr
	if !listenExplicit {
		if envListen := strings.TrimSpace(os.Getenv("TUXDRIVE_LISTEN")); envListen != "" {
			effectiveListen = envListen
		} else if settings, _, err := st.GetSettings(); err == nil && settings.RemoteAccessEnabled && settings.ListenAddr != "" {
			effectiveListen = settings.ListenAddr
		}
	}

	var sim *drive.Simulator
	if !*noSim {
		sim = drive.NewSimulator()
		if err := sim.Start(*simAddr); err != nil {
			fmt.Fprintf(os.Stderr, "Aviso: não foi possível iniciar simulador em %s: %v\n", *simAddr, err)
			sim = nil
		} else {
			defer sim.Close()
		}
	}

	engine := syncer.NewEngine(st, vault, sim)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	engine.Start(ctx)

	srv := api.NewServer(engine, paths, *webDir)
	srv.ActiveListenAddr = effectiveListen
	httpSrv := &http.Server{
		Addr:              effectiveListen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	fmt.Printf("TuxDrive daemon v%s ouvindo em http://%s\n", config.Version, effectiveListen)
	if sim != nil {
		fmt.Printf("Simulador Local Drive v3 ativo em %s\n", sim.BaseURL())
	}
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "Erro HTTP: %v\n", err)
		os.Exit(1)
	}
}

func runStatus(apiBase string) {
	body := mustReq(http.MethodGet, apiBase+"/api/v1/status", nil)
	fmt.Println(string(body))
}

func runAccounts(apiBase string, args []string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Uso: tuxdrive accounts <list|add-simulator|add-google|pause|resume|remove|approve-deletions>")
		os.Exit(1)
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list":
		fmt.Println(string(mustReq(http.MethodGet, apiBase+"/api/v1/accounts", nil)))
	case "add-simulator":
		fs := flag.NewFlagSet("add-simulator", flag.ExitOnError)
		email := fs.String("email", "julian@simulador.local", "E-mail simulado")
		name := fs.String("name", "Julian Workspace", "Nome de exibição")
		root := fs.String("root", "", "Diretório local raiz")
		mode := fs.String("docs-mode", "shortcut", "shortcut|export_office|export_pdf|ignore")
		_ = fs.Parse(rest)
		body := mustReq(http.MethodPost, apiBase+"/api/v1/auth/start", map[string]any{
			"provider":             "simulator",
			"simulatorEmail":       *email,
			"simulatorDisplayName": *name,
			"localRootPath":        config.ExpandPath(*root),
			"googleDocsMode":       *mode,
		})
		fmt.Println(string(body))
	case "add-google":
		fs := flag.NewFlagSet("add-google", flag.ExitOnError)
		root := fs.String("root", "", "Diretório local raiz")
		mode := fs.String("docs-mode", "shortcut", "shortcut|export_office|export_pdf|ignore")
		openBrowser := fs.Bool("open-browser", true, "Abrir navegador automaticamente")
		headless := fs.Bool("headless", false, "Modo servidor sem navegador local (cola URL de retorno)")
		_ = fs.Parse(rest)
		if *headless {
			*openBrowser = false
		}
		body := mustReq(http.MethodPost, apiBase+"/api/v1/auth/start", map[string]any{
			"provider":       "google",
			"localRootPath":  config.ExpandPath(*root),
			"googleDocsMode": *mode,
			"openBrowser":    *openBrowser,
		})
		fmt.Println(string(body))
		if *headless || !*openBrowser {
			var startRes struct {
				SessionID string `json:"sessionId"`
				AuthURL   string `json:"authUrl"`
			}
			if json.Unmarshal(body, &startRes) == nil && startRes.SessionID != "" && startRes.AuthURL != "" {
				fmt.Println("\n1. Abra esta URL no navegador do seu computador:")
				fmt.Println(startRes.AuthURL)
				fmt.Print("\n2. Após autorizar, cole aqui a URL http://127.0.0.1:... (ou código): ")
				reader := bufio.NewReader(os.Stdin)
				line, _ := reader.ReadString('\n')
				line = strings.TrimSpace(line)
				if line != "" {
					compBody := mustReq(http.MethodPost, apiBase+"/api/v1/auth/sessions/"+startRes.SessionID+"/complete", map[string]string{
						"callbackUrl": line,
					})
					fmt.Println(string(compBody))
				}
			}
		}
	case "pause":
		if len(rest) < 1 {
			fatalf("Informe o accountId")
		}
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/accounts/"+rest[0]+"/pause", nil)))
	case "resume":
		if len(rest) < 1 {
			fatalf("Informe o accountId")
		}
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/accounts/"+rest[0]+"/resume", nil)))
	case "remove":
		fs := flag.NewFlagSet("remove", flag.ExitOnError)
		delLocal := fs.Bool("delete-local", false, "Remover também arquivos locais")
		_ = fs.Parse(rest)
		if fs.NArg() < 1 {
			fatalf("Informe o accountId")
		}
		u := fmt.Sprintf("%s/api/v1/accounts/%s?deleteLocalFiles=%t", apiBase, fs.Arg(0), *delLocal)
		fmt.Println(string(mustReq(http.MethodDelete, u, nil)))
	case "approve-deletions":
		fs := flag.NewFlagSet("approve-deletions", flag.ExitOnError)
		action := fs.String("action", "restore_from_remote", "approve_remote_trash|restore_from_remote")
		_ = fs.Parse(rest)
		if fs.NArg() < 1 {
			fatalf("Informe o accountId")
		}
		u := fmt.Sprintf("%s/api/v1/accounts/%s/approve-deletions", apiBase, fs.Arg(0))
		fmt.Println(string(mustReq(http.MethodPost, u, map[string]string{"action": *action})))
	case "set-path":
		fs := flag.NewFlagSet("set-path", flag.ExitOnError)
		newPath := fs.String("path", "", "Novo diretório local raiz")
		mode := fs.String("mode", "move", "move|fresh")
		_ = fs.Parse(rest)
		if fs.NArg() < 1 || strings.TrimSpace(*newPath) == "" {
			fatalf("Uso: tuxdrive accounts set-path <accountId> --path <novo-caminho> [--mode move|fresh]")
		}
		u := fmt.Sprintf("%s/api/v1/accounts/%s/relocate", apiBase, fs.Arg(0))
		fmt.Println(string(mustReq(http.MethodPost, u, map[string]string{
			"newLocalRootPath": config.ExpandPath(*newPath),
			"mode":             *mode,
		})))
	default:
		fatalf("Subcomando accounts desconhecido: %s", sub)
	}
}

func runSync(apiBase string, args []string) {
	if len(args) > 0 {
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/accounts/"+args[0]+"/sync", nil)))
		return
	}
	raw := mustReq(http.MethodGet, apiBase+"/api/v1/accounts", nil)
	var out struct {
		Accounts []store.Account `json:"accounts"`
	}
	_ = json.Unmarshal(raw, &out)
	for _, a := range out.Accounts {
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/accounts/"+a.ID+"/sync", nil)))
	}
}

func runConflicts(apiBase string, args []string) {
	if len(args) == 0 {
		fatalf("Uso: tuxdrive conflicts <list|resolve|resolve-all>")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list":
		fmt.Println(string(mustReq(http.MethodGet, apiBase+"/api/v1/conflicts?status=open", nil)))
	case "resolve":
		fs := flag.NewFlagSet("resolve", flag.ExitOnError)
		res := fs.String("resolution", "keep_both", "keep_both|keep_local|keep_remote")
		_ = fs.Parse(rest)
		if fs.NArg() < 1 {
			fatalf("Informe o conflictId")
		}
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/conflicts/"+fs.Arg(0)+"/resolve", map[string]string{"resolution": *res})))
	case "resolve-all":
		fs := flag.NewFlagSet("resolve-all", flag.ExitOnError)
		accID := fs.String("account", "", "accountId opcional")
		res := fs.String("resolution", "keep_both", "keep_both|keep_local|keep_remote")
		_ = fs.Parse(rest)
		fmt.Println(string(mustReq(http.MethodPost, apiBase+"/api/v1/conflicts/resolve-all", map[string]string{
			"accountId":  *accID,
			"resolution": *res,
		})))
	default:
		fatalf("Subcomando conflicts desconhecido: %s", sub)
	}
}

func runConfig(apiBase string, args []string) {
	if len(args) == 0 || args[0] == "show" {
		fmt.Println(string(mustReq(http.MethodGet, apiBase+"/api/v1/settings", nil)))
		return
	}
	if args[0] == "set-oauth" {
		fs := flag.NewFlagSet("set-oauth", flag.ExitOnError)
		cid := fs.String("client-id", "", "Google Cloud OAuth2 Client ID")
		csec := fs.String("client-secret", "", "Google Cloud OAuth2 Client Secret")
		jsonFile := fs.String("json", "", "Arquivo JSON de credenciais OAuth baixado do Google Cloud Console")
		_ = fs.Parse(args[1:])

		clientID := strings.TrimSpace(*cid)
		clientSecret := strings.TrimSpace(*csec)
		if *jsonFile != "" {
			raw, err := os.ReadFile(config.ExpandPath(*jsonFile))
			must(err)
			var parsed struct {
				Installed *struct {
					ClientID     string `json:"client_id"`
					ClientSecret string `json:"client_secret"`
				} `json:"installed"`
				Web *struct {
					ClientID     string `json:"client_id"`
					ClientSecret string `json:"client_secret"`
				} `json:"web"`
			}
			must(json.Unmarshal(raw, &parsed))
			if parsed.Installed != nil {
				if clientID == "" {
					clientID = strings.TrimSpace(parsed.Installed.ClientID)
				}
				if clientSecret == "" {
					clientSecret = strings.TrimSpace(parsed.Installed.ClientSecret)
				}
			} else if parsed.Web != nil {
				if clientID == "" {
					clientID = strings.TrimSpace(parsed.Web.ClientID)
				}
				if clientSecret == "" {
					clientSecret = strings.TrimSpace(parsed.Web.ClientSecret)
				}
			}
		}
		if clientID == "" || clientSecret == "" {
			fatalf("Informe --client-id e --client-secret (ou --json <arquivo.json>)")
		}
		fmt.Println(string(mustReq(http.MethodPut, apiBase+"/api/v1/settings", map[string]any{
			"oauthClientId":     clientID,
			"oauthClientSecret": clientSecret,
		})))
		return
	}
	if args[0] == "set-remote" {
		fs := flag.NewFlagSet("set-remote", flag.ExitOnError)
		enable := fs.Bool("enable", false, "Ativar acesso remoto ao painel")
		disable := fs.Bool("disable", false, "Desativar acesso remoto ao painel")
		listen := fs.String("listen", "", "Endereço de escuta (ex.: 0.0.0.0:58384)")
		password := fs.String("password", "", "Senha do painel remoto (mínimo 6 caracteres)")
		allowedHosts := fs.String("allowed-hosts", "", "Lista de hosts permitidos separados por vírgula")
		cfgDir := fs.String("config-dir", "", "Override do diretório de configuração")
		dataDir := fs.String("data-dir", "", "Override do diretório de dados")
		_ = fs.Parse(args[1:])

		if *enable && *disable {
			fatalf("Use --enable OU --disable, não ambos.")
		}

		paths, err := config.ResolvePaths(*cfgDir, *dataDir)
		must(err)
		vault, err := crypto.OpenVault(paths.MasterKeyPath)
		must(err)
		st, err := store.Open(paths.DBPath)
		must(err)
		defer st.Close()

		cur, _, err := st.GetSettings()
		must(err)

		if *listen != "" {
			if _, _, err := net.SplitHostPort(strings.TrimSpace(*listen)); err != nil {
				fatalf("Endereço --listen inválido: %v", err)
			}
			must(st.SetSetting("listen_addr", strings.TrimSpace(*listen)))
		}
		if *allowedHosts != "" {
			must(st.SetSetting("remote_allowed_hosts", strings.TrimSpace(*allowedHosts)))
		}

		generatedPass := ""
		if strings.TrimSpace(*password) != "" {
			pw := strings.TrimSpace(*password)
			if len(pw) < 6 {
				fatalf("A senha remota deve ter pelo menos 6 caracteres.")
			}
			enc, err := vault.Encrypt([]byte(pw))
			must(err)
			must(st.SetSetting("remote_password_enc", enc))
		} else if *enable && !cur.HasRemotePassword {
			buf := make([]byte, 12)
			_, err := rand.Read(buf)
			must(err)
			generatedPass = base64.RawURLEncoding.EncodeToString(buf)
			enc, err := vault.Encrypt([]byte(generatedPass))
			must(err)
			must(st.SetSetting("remote_password_enc", enc))
		}

		if *enable {
			if *listen == "" && cur.ListenAddr == config.DefaultListenAddr {
				must(st.SetSetting("listen_addr", "0.0.0.0:58384"))
			}
			must(st.SetSetting("remote_access_enabled", "true"))
		} else if *disable {
			must(st.SetSetting("remote_access_enabled", "false"))
		}

		updated, _, err := st.GetSettings()
		must(err)
		fmt.Printf("Acesso remoto: %v | ListenAddr: %s | Senha configurada: %v\n",
			updated.RemoteAccessEnabled, updated.ListenAddr, updated.HasRemotePassword)
		if generatedPass != "" {
			fmt.Printf("Senha gerada automaticamente: %s\n", generatedPass)
		}
		fmt.Println("Para aplicar alterações de porta/interface, reinicie o serviço: systemctl --user restart tuxdrive.service")
		return
	}
	fatalf("Subcomando config desconhecido: %s", args[0])
}

func runFileInfo(apiBase string, args []string) {
	if len(args) < 1 {
		fatalf("Uso: tuxdrive file-info <caminho>")
	}
	abs := config.ExpandPath(args[0])
	u := apiBase + "/api/v1/files/lookup?path=" + url.QueryEscape(abs)
	fmt.Println(string(mustReq(http.MethodGet, u, nil)))
}

func runShareLink(apiBase string, args []string) {
	if len(args) < 1 {
		fatalf("Uso: tuxdrive share-link <caminho>")
	}
	abs := config.ExpandPath(args[0])
	u := apiBase + "/api/v1/files/lookup?path=" + url.QueryEscape(abs)
	raw := mustReq(http.MethodGet, u, nil)
	var res struct {
		Tracked     bool   `json:"tracked"`
		WebViewLink string `json:"webViewLink"`
	}
	_ = json.Unmarshal(raw, &res)
	if !res.Tracked || res.WebViewLink == "" {
		fatalf("Arquivo não sincronizado ou sem link web disponível.")
	}
	fmt.Println(res.WebViewLink)
}

func runOpenWeb(apiBase string, args []string) {
	if len(args) < 1 {
		fatalf("Uso: tuxdrive open-web <caminho-ou-url>")
	}
	target := args[0]
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		must(desktop.OpenURL(target))
		return
	}
	abs := config.ExpandPath(target)

	ext := strings.ToLower(filepath.Ext(abs))
	if ext == ".gdoc" || ext == ".gsheet" || ext == ".gslides" {
		if b, err := os.ReadFile(abs); err == nil {
			var doc struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(b, &doc) == nil && doc.URL != "" {
				must(desktop.OpenURL(doc.URL))
				return
			}
		}
	}

	u := apiBase + "/api/v1/files/lookup?path=" + url.QueryEscape(abs)
	raw := mustReq(http.MethodGet, u, nil)
	var res struct {
		Tracked     bool   `json:"tracked"`
		WebViewLink string `json:"webViewLink"`
	}
	_ = json.Unmarshal(raw, &res)
	if !res.Tracked || res.WebViewLink == "" {
		fatalf("Arquivo sem link web do Drive: %s", abs)
	}
	must(desktop.OpenURL(res.WebViewLink))
}

func runTray(apiBase string) {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	must(desktop.RunTray(ctx, apiBase))
}

func runService(args []string) {
	if len(args) == 0 {
		fatalf("Uso: tuxdrive service <install|uninstall|status>")
	}
	home, err := os.UserHomeDir()
	must(err)
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	unitPath := filepath.Join(unitDir, "tuxdrive.service")

	switch args[0] {
	case "install":
		exe, err := os.Executable()
		must(err)
		must(os.MkdirAll(unitDir, 0o755))
		unit := fmt.Sprintf(`[Unit]
Description=TuxDrive Google Drive Sync Daemon
After=network-online.target

[Service]
ExecStart=%s daemon
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, exe)
		must(os.WriteFile(unitPath, []byte(unit), 0o644))
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		_ = exec.Command("systemctl", "--user", "enable", "--now", "tuxdrive.service").Run()
		fmt.Println("Serviço systemd --user instalado em:", unitPath)
	case "uninstall":
		_ = exec.Command("systemctl", "--user", "disable", "--now", "tuxdrive.service").Run()
		_ = os.Remove(unitPath)
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
		fmt.Println("Serviço systemd --user removido.")
	case "status":
		cmd := exec.Command("systemctl", "--user", "status", "tuxdrive.service")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		_ = cmd.Run()
	default:
		fatalf("Subcomando service desconhecido: %s", args[0])
	}
}

func mustReq(method, endpoint string, payload any) []byte {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		must(err)
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, endpoint, bodyReader)
	must(err)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiPass := strings.TrimSpace(os.Getenv("TUXDRIVE_API_PASSWORD")); apiPass != "" {
		req.Header.Set("Authorization", "Bearer "+apiPass)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	must(err)
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	must(err)
	if resp.StatusCode >= 400 {
		fatalf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return bytes.TrimSpace(data)
}

func must(err error) {
	if err != nil {
		fatalf("%v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "Erro: "+format+"\n", args...)
	os.Exit(1)
}
