package api

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Método não permitido.")
		return
	}

	m := s.Engine.MetricsSnapshot()
	accounts, _ := s.Engine.Store.ListAccounts()
	summary, _ := s.Engine.Store.GetStatusSummary()

	statusCounts := make(map[string]int)
	trackedFilesTotal := 0
	for _, acc := range accounts {
		statusCounts[acc.Status]++
		trackedFilesTotal += acc.TrackedFilesCount
	}
	statuses := make([]string, 0, len(statusCounts))
	for st := range statusCounts {
		statuses = append(statuses, st)
	}
	sort.Strings(statuses)

	var b strings.Builder
	b.WriteString("# HELP tuxdrive_up Whether TuxDrive daemon is up.\n")
	b.WriteString("# TYPE tuxdrive_up gauge\n")
	b.WriteString("tuxdrive_up 1\n")

	b.WriteString("# HELP tuxdrive_uptime_seconds TuxDrive daemon uptime in seconds.\n")
	b.WriteString("# TYPE tuxdrive_uptime_seconds gauge\n")
	fmt.Fprintf(&b, "tuxdrive_uptime_seconds %.3f\n", m.UptimeSeconds)

	b.WriteString("# HELP tuxdrive_accounts_total Number of configured accounts by status.\n")
	b.WriteString("# TYPE tuxdrive_accounts_total gauge\n")
	if len(statuses) == 0 {
		b.WriteString("tuxdrive_accounts_total{status=\"active\"} 0\n")
	} else {
		for _, st := range statuses {
			fmt.Fprintf(&b, "tuxdrive_accounts_total{status=%q} %d\n", st, statusCounts[st])
		}
	}

	b.WriteString("# HELP tuxdrive_account_quota_used_bytes Google Drive quota used in bytes per account.\n")
	b.WriteString("# TYPE tuxdrive_account_quota_used_bytes gauge\n")
	for _, acc := range accounts {
		fmt.Fprintf(&b, "tuxdrive_account_quota_used_bytes{account_id=%q} %d\n", acc.ID, acc.QuotaUsedBytes)
	}

	b.WriteString("# HELP tuxdrive_account_quota_total_bytes Google Drive total quota in bytes per account.\n")
	b.WriteString("# TYPE tuxdrive_account_quota_total_bytes gauge\n")
	for _, acc := range accounts {
		fmt.Fprintf(&b, "tuxdrive_account_quota_total_bytes{account_id=%q} %d\n", acc.ID, acc.QuotaTotalBytes)
	}

	b.WriteString("# HELP tuxdrive_open_conflicts_total Number of open sync conflicts.\n")
	b.WriteString("# TYPE tuxdrive_open_conflicts_total gauge\n")
	fmt.Fprintf(&b, "tuxdrive_open_conflicts_total %d\n", summary.OpenConflicts)

	b.WriteString("# HELP tuxdrive_pending_delete_approvals_total Number of pending mass-delete approvals.\n")
	b.WriteString("# TYPE tuxdrive_pending_delete_approvals_total gauge\n")
	fmt.Fprintf(&b, "tuxdrive_pending_delete_approvals_total %d\n", summary.PendingDeleteApprovals)

	b.WriteString("# HELP tuxdrive_tracked_files_total Total number of tracked files across all accounts.\n")
	b.WriteString("# TYPE tuxdrive_tracked_files_total gauge\n")
	fmt.Fprintf(&b, "tuxdrive_tracked_files_total %d\n", trackedFilesTotal)

	b.WriteString("# HELP tuxdrive_sync_cycles_total Total number of completed sync cycles by result.\n")
	b.WriteString("# TYPE tuxdrive_sync_cycles_total counter\n")
	fmt.Fprintf(&b, "tuxdrive_sync_cycles_total{result=\"success\"} %d\n", m.SyncCyclesSuccess)
	fmt.Fprintf(&b, "tuxdrive_sync_cycles_total{result=\"error\"} %d\n", m.SyncCyclesError)

	b.WriteString("# HELP tuxdrive_last_sync_duration_seconds Duration of the last sync cycle in seconds.\n")
	b.WriteString("# TYPE tuxdrive_last_sync_duration_seconds gauge\n")
	fmt.Fprintf(&b, "tuxdrive_last_sync_duration_seconds %.6f\n", m.LastSyncDurationSec)

	b.WriteString("# HELP tuxdrive_transfer_bytes_total Total bytes transferred by direction.\n")
	b.WriteString("# TYPE tuxdrive_transfer_bytes_total counter\n")
	fmt.Fprintf(&b, "tuxdrive_transfer_bytes_total{direction=\"upload\"} %d\n", m.TransferBytesUp)
	fmt.Fprintf(&b, "tuxdrive_transfer_bytes_total{direction=\"download\"} %d\n", m.TransferBytesDown)

	b.WriteString("# HELP tuxdrive_transfer_errors_total Total number of file transfer errors.\n")
	b.WriteString("# TYPE tuxdrive_transfer_errors_total counter\n")
	fmt.Fprintf(&b, "tuxdrive_transfer_errors_total %d\n", m.TransferErrors)

	b.WriteString("# HELP tuxdrive_bandwidth_limit_kbps Active effective bandwidth limit in Kbps (0 = unlimited).\n")
	b.WriteString("# TYPE tuxdrive_bandwidth_limit_kbps gauge\n")
	fmt.Fprintf(&b, "tuxdrive_bandwidth_limit_kbps %d\n", m.BandwidthLimitKbps)

	schedulePausedVal := 0
	if m.SchedulePaused {
		schedulePausedVal = 1
	}
	b.WriteString("# HELP tuxdrive_schedule_paused Whether automatic sync is currently paused by schedule (1 = paused).\n")
	b.WriteString("# TYPE tuxdrive_schedule_paused gauge\n")
	fmt.Fprintf(&b, "tuxdrive_schedule_paused %d\n", schedulePausedVal)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}
