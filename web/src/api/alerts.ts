import { apiRequest, type ApiErrorBody } from "./client";

export type WayKind = "email" | "telegram" | "discord" | "slack" | "ntfy" | "web";

/** How the last message went. `failed` is a code of the server, and empty when it went well. */
export type Delivery = {
  last_at: string | null;
  failed_at: string | null;
  failed: string;
};

/** One place that messages go to. Of every secret only the end is here. */
export type AlertWay = Delivery & {
  id: string;
  kind: WayKind;
  host?: string;
  port?: number;
  user?: string;
  from?: string;
  to?: string;
  token?: string;
  chat?: string;
  address?: string;
  own_network?: boolean;
};

export type Alerts = {
  server_name: string;
  /** What the server is called when the owner chose nothing. */
  server_name_default: string;
  sign_ins: boolean;
  ways: AlertWay[];
  most_ways: number;
  /** The watch service that is called every five minutes. */
  life: (Delivery & { address: string; own_network: boolean; tells_trouble: boolean }) | null;
  /** The file on the server is damaged, so nobody is told anything. */
  unreadable: boolean;
  /** The way that was just added. */
  added?: string;
};

/** A way as it is typed. A secret that stays as it is goes along empty. */
export type WayInput = {
  kind: WayKind;
  host?: string;
  port?: number;
  user?: string;
  password?: string;
  from?: string;
  to?: string;
  token?: string;
  chat?: string;
  address?: string;
  own_network?: boolean;
};

export type AlertsAnswer = Partial<Alerts> & ApiErrorBody;

const path = "/api/v1/alerts";

function change(where: string, method: string, body: object | null, csrf: string) {
  return apiRequest<AlertsAnswer>(`${path}${where}`, { method, csrf, body: body ? JSON.stringify(body) : undefined });
}

export async function fetchAlerts(init: RequestInit = {}) {
  return apiRequest<AlertsAnswer>(path, init);
}

export function setAlerts(serverName: string, signIns: boolean, ownerPassword: string, csrf: string) {
  return change("", "PUT", { server_name: serverName, sign_ins: signIns, owner_password: ownerPassword }, csrf);
}

/** Without an `id` it is a new one. */
export function saveWay(id: string, way: WayInput, ownerPassword: string, csrf: string) {
  const body = { ...way, owner_password: ownerPassword };
  return id ? change(`/ways/${id}`, "PUT", body, csrf) : change("/ways", "POST", body, csrf);
}

export function removeWay(id: string, ownerPassword: string, csrf: string) {
  return change(`/ways/${id}`, "DELETE", { owner_password: ownerPassword }, csrf);
}

/** Sends a message now. How it went stands in the way of the answer. */
export function testWay(id: string, csrf: string) {
  return change(`/ways/${id}/test`, "POST", null, csrf);
}

/** An empty address turns it off. */
export function setLife(address: string, ownNetwork: boolean, ownerPassword: string, csrf: string) {
  return change("/life", "PUT", { address, own_network: ownNetwork, owner_password: ownerPassword }, csrf);
}

export function testLife(csrf: string) {
  return change("/life/test", "POST", null, csrf);
}
