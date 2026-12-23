import { displayText } from "../text/displayText";

export type ApiErrorBody = {
  error?: { code?: string; message?: string; fields?: Record<string, string> };
  request_id?: string;
};

export type ApiResult<T> = {
  status: number;
  body: T;
  retryAfter: string | null;
};

export type ApiRequestInit = RequestInit & {
  csrf?: string;
};

type InternalApiRequestInit = ApiRequestInit & {
  csrfRetried?: boolean;
};

const csrfHashInvalidMessage = "CSRF token is invalid";
const sessionPath = "/api/v1/session";
const loginPath = "/api/v1/auth/login";

const csrfListeners = new Set<(csrf: string) => void>();

export function subscribeCsrf(listener: (csrf: string) => void): () => void {
  csrfListeners.add(listener);
  return () => {
    csrfListeners.delete(listener);
  };
}

function publishCsrf(csrf: string): void {
  for (const listener of csrfListeners) {
    listener(csrf);
  }
}

const sessionExpiredListeners = new Set<() => void>();

/** Notified when the server no longer accepts this browser's session. */
export function subscribeSessionExpired(listener: () => void): () => void {
  sessionExpiredListeners.add(listener);
  return () => {
    sessionExpiredListeners.delete(listener);
  };
}

function publishSessionExpired(): void {
  for (const listener of sessionExpiredListeners) {
    listener();
  }
}

const answerListeners = new Set<(answered: boolean) => void>();

/** Notified of every request: whether the server answered it, whatever it said. */
export function subscribeAnswers(listener: (answered: boolean) => void): () => void {
  answerListeners.add(listener);
  return () => {
    answerListeners.delete(listener);
  };
}

function publishAnswer(answered: boolean): void {
  for (const listener of answerListeners) {
    listener(answered);
  }
}

/** While Redgres is away, the tunnel in front of it answers in its place, with a page of its own. */
export function isAnswer(result: ApiResult<unknown>): boolean {
  return result.status < 502 || (result.body as ApiErrorBody | null)?.error !== undefined;
}

function headerGet(headers: Headers, name: string): string | null {
  return headers.get(name);
}

function isCsrfHashInvalid(status: number, body: unknown): boolean {
  if (status !== 403 || body == null || typeof body !== "object") {
    return false;
  }
  const error = (body as ApiErrorBody).error;
  return error?.code === "csrf_invalid" && error.message === csrfHashInvalidMessage;
}

async function refreshSessionCsrf(): Promise<string | null> {
  const response = await fetch(sessionPath, {
    method: "GET",
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  });
  if (response.status === 401) {
    publishSessionExpired();
  }
  if (response.status !== 200) {
    return null;
  }
  let payload: { csrf_token?: unknown } = {};
  try {
    payload = (await response.json()) as { csrf_token?: unknown };
  } catch {
    return null;
  }
  if (typeof payload.csrf_token !== "string" || payload.csrf_token === "") {
    return null;
  }
  publishCsrf(payload.csrf_token);
  return payload.csrf_token;
}

export async function apiRequest<T>(
  path: string,
  init: InternalApiRequestInit = {},
): Promise<ApiResult<T>> {
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  if (init.body != null) {
    headers.set("Content-Type", "application/json");
  }
  if (init.csrf) {
    headers.set("X-CSRF-Token", init.csrf);
  }
  const { csrf: _csrf, csrfRetried, ...rest } = init;
  const response = await fetch(path, {
    ...rest,
    credentials: "same-origin",
    headers,
  }).catch((reason: unknown) => {
    // A request that was taken back says nothing about the server.
    if (!init.signal?.aborted) {
      publishAnswer(false);
    }
    throw reason;
  });
  let body = {} as T;
  try {
    body = (await response.json()) as T;
  } catch {
    body = {} as T;
  }
  const result: ApiResult<T> = {
    status: response.status,
    body,
    retryAfter: headerGet(response.headers, "Retry-After"),
  };
  publishAnswer(isAnswer(result));
  if (result.status === 401 && path !== sessionPath && path !== loginPath) {
    publishSessionExpired();
  }
  if (!csrfRetried && path !== sessionPath && isCsrfHashInvalid(result.status, result.body)) {
    const nextCsrf = await refreshSessionCsrf();
    if (nextCsrf) {
      return apiRequest<T>(path, { ...init, csrf: nextCsrf, csrfRetried: true });
    }
  }
  return result;
}

export function errorMessage(body: ApiErrorBody, fallback: string): string {
  const message = body.error?.message;
  // A refusal can carry the name of a column or a key.
  const text = typeof message === "string" && message !== "" ? displayText(message) : fallback;
  return /[.!?…]$/.test(text) ? text : `${text}.`;
}
