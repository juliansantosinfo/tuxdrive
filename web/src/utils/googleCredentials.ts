export interface GoogleOAuthJsonCredentials {
  clientId: string;
  clientSecret: string;
}

interface RawOAuthBlock {
  client_id?: unknown;
  client_secret?: unknown;
}

interface RawOAuthJson {
  installed?: RawOAuthBlock;
  web?: RawOAuthBlock;
}

export function readFileAsText(file: File): Promise<string> {
  if (typeof file.text === 'function') {
    return file.text();
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
    reader.onerror = () => reject(new Error('Não foi possível ler o arquivo selecionado.'));
    reader.readAsText(file);
  });
}

/**
 * Extracts client_id and client_secret from a Google Cloud Console OAuth JSON file
 * (supports both Desktop App "installed" and Web "web" credential formats).
 */
export function parseGoogleCredentialsJson(rawText: string): GoogleOAuthJsonCredentials {
  let parsed: RawOAuthJson;
  try {
    parsed = JSON.parse(rawText) as RawOAuthJson;
  } catch {
    throw new Error('Arquivo JSON inválido. Selecione o arquivo client_secret_*.json baixado do Google Cloud Console.');
  }

  const block = parsed?.installed ?? parsed?.web;
  if (!block || typeof block.client_id !== 'string' || !block.client_id.trim()) {
    throw new Error('O JSON não contém "installed.client_id" ou "web.client_id". Verifique o arquivo baixado do Google Cloud.');
  }

  const clientId = block.client_id.trim();
  const clientSecret = typeof block.client_secret === 'string' ? block.client_secret.trim() : '';
  if (!clientSecret) {
    throw new Error('O JSON não contém "client_secret". Gere uma credencial Desktop App no Google Cloud Console.');
  }

  return { clientId, clientSecret };
}
