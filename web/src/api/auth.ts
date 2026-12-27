import { apiRequest, errorMessage, type ApiErrorBody } from "./client";

export type ToolLinks = {
  pgadmin?: string;
  redisinsight?: string;
};

export type ExpertToolsStatus = {
  pgadmin_login?: boolean;
};

/** The sign-in before this one, and the refused ones since then. */
export type SignInBefore = {
  at: string;
  address: string;
  failed: number;
  /** Those of the refused ones that had the right password. */
  hadPassword: number;
};

export type SessionPayload = {
  sign_in?: unknown;
  owner?: { username?: string };
  csrf_token?: string;
  tool_links?: ToolLinks;
  expert_tools?: ExpertToolsStatus;
  version?: string;
  /** The family of the system on the server. */
  system?: string;
};

export type LoginSuccess = {
  owner?: { username?: string };
  csrf_token?: string;
  /** "code": the password was right, and a code is missing. */
  step?: string;
};

export function parseToolLinks(raw: unknown): ToolLinks {
  if (raw == null || typeof raw !== "object" || Array.isArray(raw)) {
    return {};
  }
  const source = raw as Record<string, unknown>;
  const parsed: ToolLinks = {};
  if (typeof source.pgadmin === "string" && source.pgadmin !== "") {
    parsed.pgadmin = source.pgadmin;
  }
  if (typeof source.redisinsight === "string" && source.redisinsight !== "") {
    parsed.redisinsight = source.redisinsight;
  }
  return parsed;
}

export function parseExpertTools(raw: unknown): ExpertToolsStatus {
  if (raw == null || typeof raw !== "object" || Array.isArray(raw)) {
    return {};
  }
  const source = raw as Record<string, unknown>;
  const parsed: ExpertToolsStatus = {};
  if (source.pgadmin_login === true) {
    parsed.pgadmin_login = true;
  }
  return parsed;
}

export function parseSignInBefore(raw: unknown): SignInBefore | null {
  if (raw == null || typeof raw !== "object" || Array.isArray(raw)) {
    return null;
  }
  const { at, address, failed, had_password: hadPassword } = raw as Record<string, unknown>;
  const count = (value: unknown) => (typeof value === "number" && value > 0 ? value : 0);
  return typeof at === "string" && typeof address === "string" ? { at, address, failed: count(failed), hadPassword: count(hadPassword) } : null;
}

export async function fetchSession() {
  return apiRequest<SessionPayload & ApiErrorBody>("/api/v1/session");
}

export async function login(username: string, password: string) {
  return apiRequest<LoginSuccess & ApiErrorBody>("/api/v1/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

/** The second step: a code of the app, or a recovery code. */
export async function loginWithCode(code: string) {
  return apiRequest<LoginSuccess & ApiErrorBody>("/api/v1/auth/login/code", { method: "POST", body: JSON.stringify({ code }) });
}

/** The owner password again, before a saved one is shown. 204 when it is right. */
export async function confirmPassword(csrf: string, password: string) {
  return apiRequest<ApiErrorBody>("/api/v1/auth/confirm", { method: "POST", csrf, body: JSON.stringify({ owner_password: password }) });
}

export type TwoStep = { on?: boolean; since?: string | null; recovery_codes_left?: number };
export type TwoStepStart = { key?: string; address?: string; qr?: string[] };
export type NewRecoveryCodes = { recovery_codes?: string[] };

const twoStepPath = "/api/v1/auth/two-step";

export async function fetchTwoStep(signal: AbortSignal) {
  return apiRequest<TwoStep & ApiErrorBody>(twoStepPath, { signal });
}

/** Makes the key for the app. Nothing is on before `turnTwoStepOn`. */
export async function startTwoStep(csrf: string, password: string) {
  return apiRequest<TwoStepStart & ApiErrorBody>(`${twoStepPath}/start`, { method: "POST", csrf, body: JSON.stringify({ owner_password: password }) });
}

export async function turnTwoStepOn(csrf: string, code: string) {
  return apiRequest<NewRecoveryCodes & ApiErrorBody>(`${twoStepPath}/on`, { method: "POST", csrf, body: JSON.stringify({ code }) });
}

export async function turnTwoStepOff(csrf: string, password: string, code: string) {
  return apiRequest<ApiErrorBody>(`${twoStepPath}/off`, { method: "POST", csrf, body: JSON.stringify({ owner_password: password, code }) });
}

export async function newRecoveryCodes(csrf: string, password: string, code: string) {
  return apiRequest<NewRecoveryCodes & ApiErrorBody>(`${twoStepPath}/recovery-codes`, {
    method: "POST",
    csrf,
    body: JSON.stringify({ owner_password: password, code }),
  });
}

/** Whether a setup link still works: 204 when it does. */
export async function checkSetupLink(token: string, signal: AbortSignal) {
  return apiRequest<ApiErrorBody>("/api/v1/setup/check", {
    method: "POST",
    body: JSON.stringify({ token }),
    signal,
  });
}

/** Creates the owner of a new server. The answer signs in, like that of `login`. */
export async function createOwner(token: string, username: string, password: string) {
  return apiRequest<LoginSuccess & ApiErrorBody>("/api/v1/setup", {
    method: "POST",
    body: JSON.stringify({ token, username, password }),
  });
}

export async function logout(csrf: string) {
  return apiRequest<ApiErrorBody>("/api/v1/auth/logout", {
    method: "POST",
    csrf,
  });
}

/** What became of something that goes by the same password. "unknown": it did not answer. */
type AfterChange = "changed" | "off" | "unchanged" | "unknown";

/** The helpers of root, which know the password themselves. */
export type PasswordFollowers = { terminal?: AfterChange; copies?: AfterChange };

export async function changePassword(csrf: string, currentPassword: string, newPassword: string) {
  return apiRequest<ApiErrorBody & PasswordFollowers & { ok?: boolean }>("/api/v1/auth/password", {
    method: "POST",
    csrf,
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
  });
}

export { errorMessage };
