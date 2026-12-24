import { apiRequest, errorMessage, type ApiErrorBody, type ApiResult } from "./client";

export { errorMessage };

export type RunningShell = { started_at: string; attached: boolean; busy: boolean };

export type TerminalInfo = {
  state: "ready" | "off" | "insecure" | "missing";
  user?: string;
  host?: string;
  wait_seconds?: number;
  session?: RunningShell | null;
};

/** `key` opens the stream and is good for this page only. It is kept in memory and nowhere else. */
export type OpenedShell = { key: string; resumed: boolean; user: string; host: string; started_at: string };

export function fetchTerminal(signal?: AbortSignal): Promise<ApiResult<{ terminal?: TerminalInfo } & ApiErrorBody>> {
  return apiRequest("/api/v1/terminal", { method: "GET", signal });
}

export function openTerminal(
  password: string,
  size: { cols: number; rows: number },
  csrf: string,
): Promise<ApiResult<{ terminal?: OpenedShell } & ApiErrorBody>> {
  return apiRequest("/api/v1/terminal/open", { method: "POST", csrf, body: JSON.stringify({ password, ...size }) });
}

export function endTerminal(csrf: string): Promise<ApiResult<ApiErrorBody>> {
  return apiRequest("/api/v1/terminal/end", { method: "POST", csrf });
}
