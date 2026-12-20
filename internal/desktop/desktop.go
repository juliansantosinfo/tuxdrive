package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Notify sends a desktop notification via notify-send if a graphical session is available.
// Degrades gracefully on headless servers.
func Notify(title, body, urgency string) {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		return
	}
	bin, err := exec.LookPath("notify-send")
	if err != nil {
		return
	}
	if urgency == "" {
		urgency = "normal"
	}
	args := []string{"-a", "TuxDrive", "-u", urgency, "-i", "tuxdrive", title, body}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, bin, args...).Run()
}

// OpenURL opens a URL or file via xdg-open.
func OpenURL(target string) error {
	bin, err := exec.LookPath("xdg-open")
	if err != nil {
		return fmt.Errorf("xdg-open não encontrado: %w", err)
	}
	cmd := exec.Command(bin, target)
	return cmd.Start()
}

// RunTray runs a lightweight tray/status companion loop polling the daemon and
// emitting desktop notifications on state/conflict changes. Registers via gdbus
// StatusNotifierWatcher if available, degrading gracefully in headless mode.
func RunTray(ctx context.Context, apiBase string) error {
	apiBase = strings.TrimRight(apiBase, "/")
	if apiBase == "" {
		apiBase = "http://127.0.0.1:58384"
	}

	// Best-effort StatusNotifierItem registration check via gdbus (non-fatal)
	if gdbus, err := exec.LookPath("gdbus"); err == nil && os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" {
		_ = exec.Command(gdbus, "call", "--session",
			"--dest", "org.kde.StatusNotifierWatcher",
			"--object-path", "/StatusNotifierWatcher",
			"--method", "org.freedesktop.DBus.Properties.Get",
			"org.kde.StatusNotifierWatcher", "IsStatusNotifierHostRegistered",
		).Run()
	}

	client := &http.Client{Timeout: 5 * time.Second}
	lastState := ""
	lastConflicts := -1

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, apiBase+"/api/v1/status", nil)
			resp, err := client.Do(req)
			if err != nil {
				if lastState != "offline" {
					lastState = "offline"
				}
				continue
			}
			var st struct {
				DaemonState string `json:"daemonState"`
				Summary     struct {
					OpenConflicts          int `json:"openConflicts"`
					PendingDeleteApprovals int `json:"pendingDeleteApprovals"`
				} `json:"summary"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&st)
			_ = resp.Body.Close()

			if lastConflicts >= 0 && st.Summary.OpenConflicts > lastConflicts {
				Notify("TuxDrive: Conflito detectado",
					fmt.Sprintf("Há %d conflito(s) aguardando decisão.", st.Summary.OpenConflicts),
					"normal",
				)
			}
			if st.DaemonState == "attention_required" && lastState != "attention_required" {
				Notify("TuxDrive: Atenção necessária",
					"Verifique conflitos ou aprovações de exclusão no painel.",
					"critical",
				)
			}
			lastState = st.DaemonState
			lastConflicts = st.Summary.OpenConflicts
		}
	}
}
