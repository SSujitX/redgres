import { apiRequest, errorMessage, type ApiErrorBody } from "./client";

export type ToolLinks = {
  pgadmin?: string;
  redisinsight?: string;
};

export type ExpertToolsStatus = {
  pgadmin_login?: boolean;
};

export type SessionPayload = {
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

export async function fetchSession() {
  return apiRequest<SessionPayload & ApiErrorBody>("/api/v1/session");
}

export async function login(username: string, password: string) {
  return apiRequest<LoginSuccess & ApiErrorBody>("/api/v1/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password }),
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
