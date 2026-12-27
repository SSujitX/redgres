const thisComputer = /^(localhost|127(\.\d{1,3}){3}|\[::1\])$/;

/** Whether nobody on the way can read what is typed: over HTTPS, or on an address of this computer, as through SSH. */
export function isPrivateConnection({ protocol, hostname }: Pick<Location, "protocol" | "hostname"> = window.location): boolean {
  return protocol === "https:" || thisComputer.test(hostname);
}

/** The way without a domain: through SSH, from a computer of the owner. */
export function tunnelCommand(): string {
  return `ssh -L 8790:127.0.0.1:8790 root@${window.location.hostname.replace(/^\[|\]$/g, "")}`;
}

/** Where the console answers while the tunnel is open. */
export const tunnelAddress = "http://127.0.0.1:8790";

/** Whether an address of the audit log is this server itself. A browser that comes through SSH looks like that. */
export function isThisServer(address: string): boolean {
  return address === "::1" || address.startsWith("127.");
}
