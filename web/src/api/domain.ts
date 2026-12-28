import { apiRequest, errorMessage, type ApiErrorBody } from "./client";

export type DomainHostnames = {
  console?: string;
  db?: string;
  rs?: string;
  pgadmin?: string;
  redis?: string;
};

export type DomainActivityStep = {
  id?: string;
  label?: string;
  state?: "pending" | "running" | "done" | "failed" | string;
  failure_code?: string;
  retry_after?: string;
};

export type DomainActivity = {
  operation?: string;
  in_progress?: boolean;
  steps?: DomainActivityStep[];
};

export type DomainStatusPayload = {
  configured?: boolean;
  zone?: string;
  hostname?: string;
  hostnames?: DomainHostnames;
  origin_ip?: string;
  instructions?: string[];
  access?: string;
  tls?: Record<string, string>;
  credential?: "api_token" | "oauth" | "none";
  dns_provider?: string;
  bootstrap_still_open?: boolean;
  tunnel_id?: string;
  disconnect_pending?: boolean;
  activity?: DomainActivity;
  request_id?: string;
};

export type DomainApplyPayload = {
  zone?: string;
  hostname?: string;
  hostnames?: DomainHostnames;
  origin_ip?: string;
  tunnel_id?: string;
  instructions?: string[];
  dns_provider?: string;
  bootstrap_still_open?: boolean;
  access?: string;
  tls?: Record<string, string>;
  request_id?: string;
};

export type DomainOkPayload = {
  ok?: boolean;
  access?: string;
  authorize_url?: string;
  redirect_uri?: string;
  scopes?: string[];
  tls?: Record<string, string>;
  bootstrap_still_open?: boolean;
  bootstrap_closed?: boolean;
  /** Only on a disconnect, and only false: a root copy of the Cloudflare token may remain. */
  root_copy_removed?: boolean;
  bootstrap_ufw_removed?: boolean;
  bootstrap_ufw_attempted?: boolean;
  request_id?: string;
};

export type DomainApplyInput = {
  zone: string;
  originIP: string;
  hostnames: DomainHostnames;
  dnsProvider?: "cloudflare" | "manual";
  replaceExisting?: boolean;
};

/** What the root job of the server could not do last. */
export type DomainProblem = {
  what: "renewal" | "copy" | "trial";
  code: string;
  at?: string;
  retry_after?: string;
};

/** How the domain stands now, as asked from the databases, from Cloudflare and from outside. */
export type DomainHealth = {
  checked_at: string;
  certificate?: {
    state: "valid" | "other" | "no_tls" | "ending" | "old" | "expired" | "no_answer";
    service?: string;
    not_after?: string;
    renewed_until?: string;
    problem?: DomainProblem;
  };
  token?: { state: "works" | "refused" | "wrong_zone" | "lacks_right" | "none" | "unknown"; right?: string };
  door?: { state: "closed" | "open" | "no_answer" | "unknown" };
};

type HealthPayload = { [Part in keyof DomainHealth]?: unknown } & ApiErrorBody;

function part(raw: unknown): Record<string, unknown> {
  return typeof raw === "object" && raw !== null ? (raw as Record<string, unknown>) : {};
}

function text(raw: unknown): string | undefined {
  return typeof raw === "string" && raw !== "" ? raw : undefined;
}

function oneOf<Value extends string>(raw: unknown, values: readonly Value[]): Value | undefined {
  return values.find((value) => value === raw);
}

/** Null when the answer is not one about the domain. A part that says nothing known is left out. */
export function parseDomainHealth(raw: HealthPayload): DomainHealth | null {
  const checked = text(raw.checked_at);
  if (checked === undefined) {
    return null;
  }
  const health: DomainHealth = { checked_at: checked };
  const certificate = part(raw.certificate);
  const state = oneOf(certificate.state, ["valid", "other", "no_tls", "ending", "old", "expired", "no_answer"]);
  if (state) {
    const problem = part(certificate.problem);
    const what = oneOf(problem.what, ["renewal", "copy", "trial"]);
    health.certificate = {
      state,
      service: text(certificate.service),
      not_after: text(certificate.not_after),
      renewed_until: text(certificate.renewed_until),
      problem: what && { what, code: text(problem.code) ?? "", at: text(problem.at), retry_after: text(problem.retry_after) },
    };
  }
  const token = part(raw.token);
  const accepted = oneOf(token.state, ["works", "refused", "wrong_zone", "lacks_right", "none", "unknown"]);
  if (accepted) {
    health.token = { state: accepted, right: text(token.right) };
  }
  const door = oneOf(part(raw.door).state, ["closed", "open", "no_answer", "unknown"]);
  if (door) {
    health.door = { state: door };
  }
  return health;
}

export async function fetchDomainHealth(init: RequestInit = {}) {
  return apiRequest<HealthPayload>("/api/v1/domain/health", init);
}

export async function fetchDomain(init: RequestInit = {}) {
  return apiRequest<DomainStatusPayload & ApiErrorBody>("/api/v1/domain", init);
}

/** Replacing the token of a domain that is connected takes the owner's Redgres password. */
export async function setDomainToken(token: string, csrf: string, ownerPassword?: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/token", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify(ownerPassword === undefined ? { token } : { token, owner_password: ownerPassword }),
  });
}

export async function applyDomain(input: DomainApplyInput, csrf: string, init: RequestInit = {}) {
  const body: Record<string, unknown> = {
    zone: input.zone,
    origin_ip: input.originIP,
    hostnames: input.hostnames,
  };
  if (input.dnsProvider === "manual") {
    body.dns_provider = "manual";
  }
  if (input.replaceExisting) {
    body.replace_existing = true;
  }
  return apiRequest<DomainApplyPayload & ApiErrorBody>("/api/v1/domain/apply", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify(body),
  });
}

export async function setDomainAccessPolicy(emails: string[], csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/access-policy", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ emails }),
  });
}

/** With a domain connected this and the sign-in itself take the owner's Redgres password, as a new token does. */
export async function setDomainOAuthClient(
  clientID: string,
  clientSecret: string,
  ownerPassword: string,
  csrf: string,
  init: RequestInit = {},
) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/oauth-client", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ client_id: clientID, client_secret: clientSecret, owner_password: ownerPassword }),
  });
}

export async function startDomainOAuth(ownerPassword: string, csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/oauth/start", {
    ...init,
    method: "POST",
    csrf,
    body: JSON.stringify({ owner_password: ownerPassword }),
  });
}

export async function issueDomainTLS(csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/tls/issue", {
    ...init,
    method: "POST",
    csrf,
  });
}

export async function verifyDomainManual(csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & { results?: Record<string, string> } & ApiErrorBody>(
    "/api/v1/domain/manual/verify",
    {
      ...init,
      method: "POST",
      csrf,
    },
  );
}

export async function confirmDomainManualAccess(csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/manual/confirm-access", {
    ...init,
    method: "POST",
    csrf,
  });
}

export async function confirmDomainReachable(csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain/confirm-reachable", {
    ...init,
    method: "POST",
    csrf,
  });
}

export async function disconnectDomain(csrf: string, init: RequestInit = {}) {
  return apiRequest<DomainOkPayload & ApiErrorBody>("/api/v1/domain", {
    ...init,
    method: "DELETE",
    csrf,
  });
}

export { errorMessage };
