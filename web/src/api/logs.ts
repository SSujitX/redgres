import { apiRequest, errorMessage, type ApiErrorBody, type ApiResult } from "./client";

export { errorMessage };

/** `origin` names the file, unit or container a log comes from. */
export type LogSource = { id: string; available: boolean; origin: string };

export type LogLevel = "error" | "warning" | "info" | "debug";

export type LogEntry = {
  id: string;
  time: string;
  level: LogLevel;
  origin: string;
  text: string;
  /** Longer than what the server sends. */
  cut: boolean;
};

/** `older` and `newest` are positions to go on from. `partial` says the server stopped looking early. */
export type LogPage = { entries: LogEntry[]; older: string; newest: string; partial: boolean };

export type LogSpan = "15m" | "1h" | "24h" | "7d";

export type LogQuery = { source: string; level: "" | "warning" | "error"; since: "" | LogSpan; text: string };

export function fetchLogSources(signal?: AbortSignal): Promise<ApiResult<{ sources?: LogSource[] } & ApiErrorBody>> {
  return apiRequest("/api/v1/logs", { method: "GET", signal });
}

export function fetchLog(
  query: LogQuery,
  page: { limit: number; before?: string; after?: string },
  signal?: AbortSignal,
): Promise<ApiResult<Partial<LogPage> & ApiErrorBody>> {
  const values = new URLSearchParams({ limit: String(page.limit) });
  const optional = { level: query.level, since: query.since, q: query.text, before: page.before, after: page.after };
  for (const [name, value] of Object.entries(optional)) {
    if (value) {
      values.set(name, value);
    }
  }
  return apiRequest(`/api/v1/logs/${encodeURIComponent(query.source)}?${values}`, { method: "GET", signal });
}
