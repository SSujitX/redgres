import { countOf } from "../../text/formatCount";

/** Addresses as the owner types them. The server checks them again and brings them to one form. */

export const everyAddress = ["0.0.0.0/0", "::/0"];

/**
 * Where the containers on this server come from. Docker gives every network a range below 172.16.0.0/12 until these
 * are used up, which takes 15 networks, and goes on in 192.168.0.0/16. Many websites in containers get there.
 */
export const containerNetworks = ["172.16.0.0/12", "192.168.0.0/16"];

const maxSources = 32;

function isIpv4(text: string): boolean {
  const parts = text.split(".");
  return parts.length === 4 && parts.every((part) => /^(0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

export function isIpv6(text: string): boolean {
  if (!text.includes(":") || !/^[0-9a-f:.]+$/i.test(text)) {
    return false;
  }
  try {
    return new URL(`http://[${text}]/`).hostname !== "";
  } catch {
    return false;
  }
}

function isSource(text: string): boolean {
  const [address = "", bits, ...rest] = text.split("/");
  const longest = isIpv4(address) ? 32 : isIpv6(address) ? 128 : -1;
  if (longest < 0 || rest.length > 0) {
    return false;
  }
  return bits === undefined || (/^(0|[1-9]\d{0,2})$/.test(bits) && Number(bits) <= longest);
}

/** One entry for each line. Commas and spaces separate as well, as in a list that was pasted. */
export function readSources(text: string): string[] {
  return [...new Set(text.split(/[\s,;]+/).filter(Boolean))];
}

/** What is wrong with the list, or an empty text. */
export function sourcesProblem(sources: string[]): string {
  if (sources.length === 0) {
    return "Enter at least one address.";
  }
  const wrong = sources.find((source) => !isSource(source));
  if (wrong !== undefined) {
    return `“${wrong}” is not an IP address or a network.`;
  }
  const all = sources.find((source) => isEveryAddress([source]));
  if (all !== undefined) {
    const much = all.endsWith("/0") ? "stands for every address" : "is so large that it comes close to every address";
    return `${all} ${much}. If you want that, choose “Every address” above.`;
  }
  return sources.length > maxSources
    ? `Enter at most ${maxSources} addresses. A network such as 10.0.0.0/8 stands for many.`
    : "";
}

/** What is wrong with the address of this server, or an empty text. */
export function hostProblem(host: string): string {
  if (/^(127\.|localhost$|\[?::1\]?$)/i.test(host)) {
    return "This is what the server calls itself. Enter the address that other computers use.";
  }
  if (isIpv4(host) || isIpv6(host.replace(/^\[|\]$/g, ""))) {
    return "";
  }
  const label = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/i;
  const labels = host.replace(/\.$/, "").split(".");
  const named = labels.length > 1 && labels.every((part) => label.test(part)) && !/^\d+$/.test(labels.at(-1) ?? "");
  return named ? "" : "Enter an IP address or a host name, without https:// and without a port.";
}

/** Also for networks so large that they come to the same, with the limits of EveryAddress in internal/pgaccess. */
export function isEveryAddress(sources: string[]): boolean {
  return sources.some((source) => {
    const [address = "", bits] = source.split("/");
    return bits !== undefined && Number(bits) < (address.includes(":") ? 16 : 8);
  });
}

/** 203.0.113.7/32 is the one address 203.0.113.7. */
export function shortSource(source: string): string {
  return source.replace(source.includes(":") ? /\/128$/ : /\/32$/, "");
}

/** How many computers and networks a list stands for, as in "2 addresses and 1 network". */
export function countSources(sources: string[]): string {
  const networks = sources.filter((source) => shortSource(source).includes("/")).length;
  const addresses = sources.length - networks;
  return [
    addresses > 0 ? countOf(addresses, "address", "addresses") : "",
    networks > 0 ? countOf(networks, "network", "networks") : "",
  ]
    .filter(Boolean)
    .join(" and ");
}
