const thisComputer = /^(localhost|127(\.\d{1,3}){3}|\[::1\])$/;

/** Whether nobody on the way can read what is typed: over HTTPS, or on an address of this computer, as through SSH. */
export function isPrivateConnection({ protocol, hostname }: Pick<Location, "protocol" | "hostname"> = window.location): boolean {
  return protocol === "https:" || thisComputer.test(hostname);
}
