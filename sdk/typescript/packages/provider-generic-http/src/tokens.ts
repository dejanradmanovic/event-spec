import type { OAuth2Config, Token, TokenSource } from './config';
import { formEncode, formEscape, HttpError, redactUrl } from './http';
import type { Transport } from './http';

// MAX_REFRESH_MARGIN_MS is how long before a token expires it is refreshed, unless a tenth
// of the token's lifetime is shorter.
const MAX_REFRESH_MARGIN_MS = 60_000;

// refreshTime is when a token obtained at start and expiring at expiresAt is refreshed;
// undefined means it is used until rejected.
export function refreshTime(start: number, expiresAt: Date | undefined): number | undefined {
  if (!expiresAt) return undefined;
  const expiry = expiresAt.getTime();
  return expiry - Math.min(MAX_REFRESH_MARGIN_MS, (expiry - start) / 10);
}

// TokenCache holds one access token and refreshes it: before it expires, and when an
// endpoint rejects it. Only one fetch runs at a time; callers that need a token meanwhile
// wait for it.
export class TokenCache {
  private token: string | undefined;
  private refreshAt: number | undefined;
  private inflight: Promise<string> | undefined;

  constructor(
    private readonly fetchToken: TokenSource,
    private readonly now: () => number = Date.now,
  ) {}

  async get(): Promise<string> {
    if (this.token && (this.refreshAt === undefined || this.now() < this.refreshAt)) {
      return this.token;
    }
    this.inflight ??= this.fetch().finally(() => {
      this.inflight = undefined;
    });
    return this.inflight;
  }

  // invalidate drops the token if it is still the one an endpoint rejected, so concurrent
  // rejections of the same token cause one refresh.
  invalidate(rejected: string): void {
    if (this.token === rejected) this.token = undefined;
  }

  private async fetch(): Promise<string> {
    const start = this.now();
    const tok = await this.fetchToken();
    if (!tok.accessToken) throw new Error('the token source returned an empty access token');
    this.token = tok.accessToken;
    this.refreshAt = refreshTime(start, tok.expiresAt);
    return tok.accessToken;
  }
}

// oauth2Source returns a TokenSource that fetches tokens from an OAuth 2.0 token endpoint.
export function oauth2Source(cfg: OAuth2Config, tokenUrl: URL, transport: Transport): TokenSource {
  const grant = cfg.grantType ?? 'client_credentials';
  let refreshToken = cfg.refreshToken;
  const label = `token endpoint ${redactUrl(tokenUrl)}`;

  return async (): Promise<Token> => {
    const form: Record<string, string> = { grant_type: grant };
    if (grant === 'refresh_token' && refreshToken) form.refresh_token = refreshToken;
    if (cfg.scopes?.length) form.scope = cfg.scopes.join(' ');
    Object.assign(form, cfg.params ?? {});
    const headers: Record<string, string> = {
      'Content-Type': 'application/x-www-form-urlencoded',
      Accept: 'application/json',
    };
    const basic = !!cfg.clientSecret && cfg.clientAuth !== 'post';
    if (basic) {
      // RFC 6749 section 2.3.1: the credentials are form-encoded before Basic encoding.
      headers.Authorization =
        'Basic ' + btoa(`${formEscape(cfg.clientId)}:${formEscape(cfg.clientSecret ?? '')}`);
    } else {
      form.client_id = cfg.clientId;
      if (cfg.clientSecret) form.client_secret = cfg.clientSecret;
    }

    const start = Date.now();
    const resp = await transport.send(
      transport.rewrite(tokenUrl),
      { method: 'POST', headers, body: formEncode(form) },
      label,
    );
    const text = await resp.text();
    if (resp.status < 200 || resp.status >= 300) {
      throw new HttpError(`${label}: ${tokenError(resp.status, text)}`, resp.status);
    }
    let body: Record<string, unknown>;
    try {
      body = JSON.parse(text) as Record<string, unknown>;
    } catch {
      throw new Error(`${label}: the response is not a JSON token response`);
    }
    const accessToken = typeof body.access_token === 'string' ? body.access_token : '';
    if (!accessToken) throw new Error(`${label}: the response has no access_token`);
    const tokenType = typeof body.token_type === 'string' ? body.token_type : '';
    if (tokenType && tokenType.toLowerCase() !== 'bearer') {
      throw new Error(`${label}: token_type "${tokenType}" is not supported; want Bearer`);
    }
    const token: Token = { accessToken };
    const expiresIn = Number(body.expires_in);
    if (Number.isFinite(expiresIn) && expiresIn > 0) {
      token.expiresAt = new Date(start + expiresIn * 1000);
    }
    if (typeof body.refresh_token === 'string' && body.refresh_token) {
      const rotated = body.refresh_token !== refreshToken;
      refreshToken = body.refresh_token;
      if (rotated) cfg.onRefreshToken?.(body.refresh_token);
    }
    return token;
  };
}

// tokenError describes a failed token response by its status and its RFC 6749 error code
// and description, which carry no secrets.
function tokenError(status: number, text: string): string {
  let msg = `HTTP ${status}`;
  try {
    const e = JSON.parse(text) as { error?: unknown; error_description?: unknown };
    if (typeof e.error === 'string' && e.error) {
      msg += `: ${e.error}`;
      if (typeof e.error_description === 'string' && e.error_description) {
        msg += ` (${e.error_description})`;
      }
    }
  } catch {
    // Not an RFC 6749 error body.
  }
  return msg;
}
