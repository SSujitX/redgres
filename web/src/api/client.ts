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
  passwordAsked?: boolean;
};

/** Ends early, and without an error, when nobody waits any more. */
export function pause(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const done = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, signal?.aborted ? 0 : ms);
    signal?.addEventListener("abort", done);
  });
}

const csrfHashInvalidMessage = "CSRF token is invalid";
const sessionPath = "/api/v1/session";
/** Before a session there is none that could end. */
const signInPaths = ["/api/v1/auth/login", "/api/v1/auth/login/code"];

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

/** Why the server ended a session before its time. Only the browser that had it is told. */
export type SessionEnd = { reason: string; at: string; address: string };

export function sessionEnd(body: unknown): SessionEnd | null {
  const fields = (body as ApiErrorBody | null)?.error?.fields;
  return fields?.reason && fields.at ? { reason: fields.reason, at: fields.at, address: fields.address ?? "" } : null;
}

const sessionExpiredListeners = new Set<(end: SessionEnd | null) => void>();

/** Notified when the server no longer accepts this browser's session. */
export function subscribeSessionExpired(listener: (end: SessionEnd | null) => void): () => void {
  sessionExpiredListeners.add(listener);
  return () => {
    sessionExpiredListeners.delete(listener);
  };
}

function publishSessionExpired(body: unknown): void {
  for (const listener of sessionExpiredListeners) {
    listener(sessionEnd(body));
  }
}

/** Asks for the owner password. Resolves to true once the server took it, and to false when the owner does not want to. */
type AskPassword = (signal?: AbortSignal | null) => Promise<boolean>;

let askPassword: AskPassword | null = null;

/** The console has one dialog for this, whatever page wants to show a saved password. */
export function setAskPassword(ask: AskPassword): () => void {
  askPassword = ask;
  return () => {
    if (askPassword === ask) {
      askPassword = null;
    }
  };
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
    publishSessionExpired(await response.json().catch(() => null));
  }
  if (response.status !== 200) {
    return null;
  }
  let payload: { csrf_token?: unknown };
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

export async function apiRequest<T>(path: string, init: InternalApiRequestInit = {}): Promise<ApiResult<T>> {
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  if (init.body != null) {
    headers.set("Content-Type", typeof init.body === "string" ? "application/json" : "application/octet-stream");
  }
  if (init.csrf) {
    headers.set("X-CSRF-Token", init.csrf);
  }
  const { csrf: _csrf, csrfRetried, passwordAsked, ...rest } = init;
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
  let body: T;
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
  if (result.status === 401 && path !== sessionPath && !signInPaths.includes(path)) {
    publishSessionExpired(result.body);
  }
  if (!csrfRetried && path !== sessionPath && isCsrfHashInvalid(result.status, result.body)) {
    const nextCsrf = await refreshSessionCsrf();
    if (nextCsrf) {
      return apiRequest<T>(path, { ...init, csrf: nextCsrf, csrfRetried: true });
    }
  }
  if (!passwordAsked && result.status === 403 && (result.body as ApiErrorBody | null)?.error?.code === "password_needed") {
    if (await askPassword?.(init.signal)) {
      return apiRequest<T>(path, { ...init, passwordAsked: true });
    }
  }
  return result;
}

/** Nobody answered, or something did that is not Redgres. */
export const noAnswer = "Redgres did not answer.";
/** The same to a rotation, which goes on without the page. */
export const rotationUnanswered = "Redgres did not answer, so the password may have been changed. Reveal shows the one that works.";
export const sessionExpired = "Your session has expired. Sign in again to continue.";

/** What the server says about a part it cannot reach, and what the owner would say. */
const causes: Record<string, string> = {
  "PostgreSQL is unavailable.": "PostgreSQL did not answer.",
  "Redis is unavailable.": "Redis did not answer.",
  "Control-plane storage is unavailable.": "Redgres could not reach its own data.",
  "Backup status is unavailable.": "Redgres could not read the result of the last backup.",
  "The logs of this server are unavailable.": "Redgres could not read the logs.",
};

export function errorMessage(body: ApiErrorBody, fallback: string): string {
  const message = body.error?.message;
  // A refusal can carry the name of a column or a key.
  const text = typeof message === "string" && message !== "" ? displayText(message) : fallback;
  const sentence = /[.!?…]$/.test(text) ? text : `${text}.`;
  // To try again is what the button beside it says.
  return causes[sentence] ?? sentence.replace(/ Try again\.$/, "");
}

/**
 * Why something is not shown: what is wrong, and what that means. `missing` ends the sentence, such as
 * "the databases cannot be listed". Without a result nobody answered.
 */
export function loadMessage(result: ApiResult<unknown> | null, missing: string): string {
  if (result?.status === 401) {
    return sessionExpired;
  }
  const said = result && isAnswer(result) ? (result.body as ApiErrorBody | null)?.error?.message : "";
  const reason = said ? errorMessage({ error: { message: said } }, "") : noAnswer;
  return reason === noAnswer || Object.values(causes).includes(reason) ? `${reason.slice(0, -1)}, so ${missing}.` : reason;
}
