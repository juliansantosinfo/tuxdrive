export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const idx = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / Math.pow(1024, idx);
  return `${value >= 10 || idx === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[idx]}`;
}

export function formatDateTime(iso: string): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return new Intl.DateTimeFormat('pt-BR', {
    dateStyle: 'short',
    timeStyle: 'short',
  }).format(d);
}

export function formatRelativeTime(iso: string): string {
  if (!iso) return 'Nunca';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.round((Date.now() - d.getTime()) / 1000);
  if (diffSec < 10) return 'agora mesmo';
  if (diffSec < 60) return `há ${diffSec}s`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `há ${diffMin} min`;
  const diffHours = Math.floor(diffMin / 60);
  if (diffHours < 24) return `há ${diffHours} h`;
  const diffDays = Math.floor(diffHours / 24);
  return `há ${diffDays} d`;
}

export function getInitials(displayName: string, email: string): string {
  const source = (displayName || email || 'TD').trim();
  const parts = source.split(/\s+/);
  if (parts.length >= 2) {
    return `${parts[0][0]}${parts[1][0]}`.toUpperCase();
  }
  return source.slice(0, 2).toUpperCase();
}

export function quotaPercentage(used: number, total: number): number {
  if (!total || total <= 0) return 0;
  return Math.min(100, Math.max(0, Math.round((used / total) * 100)));
}

export function formatQuotaDisplay(
  used: number,
  total: number,
): { left: string; right: string | null; summary: string; pct: number } {
  if (total > 0) {
    const left = formatBytes(used);
    const right = formatBytes(total);
    const pct = quotaPercentage(used, total);
    return {
      left,
      right,
      summary: `${left} de ${right} (${pct}%)`,
      pct,
    };
  }
  if (used > 0) {
    const left = formatBytes(used);
    return {
      left,
      right: 'Ilimitado',
      summary: `${left} / Ilimitado`,
      pct: 0,
    };
  }
  return {
    left: 'Cota pendente',
    right: null,
    summary: 'Aguardando leitura',
    pct: 0,
  };
}

export function humanizeSyncError(msg: string): string {
  if (!msg) return '';
  const lower = msg.toLowerCase();
  if (
    msg.includes('ACCESS_TOKEN_SCOPE_INSUFFICIENT') ||
    lower.includes('insufficient authentication scopes')
  ) {
    return "Faltou marcar a permissão do Google Drive durante o login. Clique em Reconectar e marque a caixa [✓] 'Ver, editar, criar e excluir todos os seus arquivos do Google Drive' na tela do Google.";
  }
  return msg;
}
