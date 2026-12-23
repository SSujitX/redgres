import { createContext, useContext } from "react";

/** The family of the system on the server: Ubuntu and Debian, or AlmaLinux. Their commands differ. */
export type ServerSystem = "debian" | "rhel";

export function parseServerSystem(raw: unknown): ServerSystem {
  return raw === "rhel" ? "rhel" : "debian";
}

export const ServerSystemContext = createContext<ServerSystem>("debian");

export function useServerSystem(): ServerSystem {
  return useContext(ServerSystemContext);
}
