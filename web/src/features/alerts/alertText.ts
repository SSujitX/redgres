import type { AlertWay, WayKind } from "../../api/alerts";
import { displayText } from "../../text/displayText";

export const kinds: Record<WayKind, { name: string; about: string }> = {
  email: { name: "E-mail", about: "Through the mailbox you have, or a service that sends mail." },
  telegram: { name: "Telegram", about: "From a bot of your own, which is made in the app within a minute." },
  discord: { name: "Discord", about: "Into a channel of a Discord server that you manage." },
  slack: { name: "Slack", about: "Into a channel of your workspace." },
  ntfy: { name: "ntfy", about: "A free app for the phone and the computer. It needs no account." },
  web: { name: "Another web address", about: "For a program of your own, or a service that takes JSON." },
};

/** The server in a web address, for the name of a row. */
export function hostIn(address = ""): string {
  return displayText(/^https?:\/\/([^/]+)/.exec(address)?.[1] ?? "");
}

export function wayName({ kind, to = "", address }: Pick<AlertWay, "kind" | "to" | "address">): string {
  switch (kind) {
    case "email":
      return `E-mail to ${displayText(to)}`;
    case "ntfy":
      return `ntfy at ${hostIn(address)}`;
    case "web":
      return `Web address at ${hostIn(address)}`;
    default:
      // A page that stays open while the server is updated can get a kind that it does not know.
      return Object.hasOwn(kinds, kind) ? kinds[kind].name : displayText(kind);
  }
}

type Part = WayKind | "life";

const newWebhook = "This address does not work any more. Make a new webhook and enter its address.";
const pressStart = "Open the bot in Telegram and press Start.";
const otherPort = "Many hosting companies block it. Choose another port.";

/** Why the last message did not go out, and what to do. The codes are those of `internal/notify`. */
const failures: Record<string, string | ((part: Part, way?: AlertWay) => string)> = {
  host_unknown: (part, way) =>
    part === "email" ? `There is no mail server ${displayText(way?.host ?? "")}. Check its name.` : "No server has this name. Check the address.",
  address_refused: (part) =>
    part === "email"
      ? "This name leads to this server itself. Enter the mail server of your provider."
      : "This address leads to this server itself or to a place where nobody receives messages.",
  no_connection: (part, way) =>
    part === "email" ? `The mail server takes no connection on port ${way?.port ?? ""}. ${otherPort}` : "The other side takes no connection.",
  timed_out: (part, way) =>
    part === "email" ? `The mail server did not answer on port ${way?.port ?? ""}. ${otherPort}` : "The other side did not answer in time.",
  certificate: "The other side could not prove who it is, because its certificate is not valid. So nothing was sent.",
  no_tls: "The mail server does not encrypt on this port, so nothing was sent. Choose port 465.",
  sign_in_refused: "The mail server refused the user name or the password. Many mail services want an app password here.",
  sender_refused: "The mail server refused the sender. Most accept only the address of the mailbox.",
  recipient_refused: "The mail server refused the address that the messages go to. Check it.",
  not_allowed: (part) =>
    ({
      email: "The mail server refused the message.",
      telegram: "Telegram does not know this token. Copy it again from @BotFather.",
      discord: newWebhook,
      slack: newWebhook,
      ntfy: "This topic is protected. Enter an access token that may write to it.",
      web: "The other side refused the message, because Redgres is not allowed to send there.",
      life: "The watch service refused the call. Copy the address again.",
    })[part],
  not_found: (part) =>
    part === "discord" || part === "slack"
      ? newWebhook
      : part === "life"
        ? "The watch service does not know this address any more. Copy the address again."
        : "There is nothing at this address. Check it.",
  chat_unknown: `Telegram does not know this chat. ${pressStart}`,
  bot_blocked: `You blocked the bot, or it was removed from the group. ${pressStart}`,
  no_answer: "The mail server took the message and did not say whether it delivers it. Look whether it has arrived.",
  several_wrote:
    "More than one person wrote to this bot, so Redgres cannot tell which chat is yours. Enter its number, or make a new bot and save right after you press Start.",
  nobody_wrote: `Nobody has written to the bot yet. ${pressStart} Then save again.`,
  bot_taken: "Another program reads what is written to this bot. Make a bot for Redgres alone, or enter the number of the chat.",
  too_many: "The other side has had too many messages in a short time. Redgres tries again later.",
  redirected: "This address sends Redgres on to another one. Enter that one.",
  refused: "The other side refused the message.",
  server_error: "The other side has a problem of its own. Redgres tries again later.",
};

export function failureText(code: string, part: Part, way?: AlertWay): string {
  const text = Object.hasOwn(failures, code) ? failures[code] : "The message did not go out.";
  return typeof text === "string" ? text : text(part, way);
}

const needed = "This is needed.";

const shapes: Partial<Record<Part, string>> = {
  discord: "The address of a webhook begins with https://discord.com/api/webhooks/.",
  slack: "The address of a webhook begins with https://hooks.slack.com/services/.",
  ntfy: "The address ends with the name of the topic, such as https://ntfy.sh/my-server.",
};

const fields: Record<string, string> = {
  host: "Enter the name of a mail server, such as smtp.example.com.",
  port: "Choose one of the ports.",
  user: "Mail servers take only letters without accents, digits and signs here.",
  password: "Mail servers take only letters without accents, digits and signs here.",
  from: "Enter one e-mail address, such as server@example.com.",
  to: "Enter one e-mail address, such as you@example.com.",
  chat: "Enter the number of the chat, or the name of a channel that begins with @.",
  server_name: "Use at most 60 letters, digits and signs.",
};

/** What is wrong with one field, in the words of its label. The reasons are those of `internal/notify`. */
export function fieldText(field: string, reason: string, part: Part): string {
  switch (reason) {
    case "missing":
      return needed;
    case "invalid":
      if (field === "address") {
        return shapes[part] ?? "Enter a whole web address, such as https://example.com/hook.";
      }
      if (field === "token") {
        return part === "telegram" ? "A token looks like 123456789:AAEx, only longer. Copy the whole one." : "This is not a token of ntfy.";
      }
      return fields[field] ?? "Check this.";
    case "not_https":
      return "The address must begin with https://, so that nobody can read along.";
    case "not_private":
      return "This address is in the internet, not in your own network. It must begin with https://.";
    case "own":
      return "This address leads to this server itself.";
    default:
      return failureText(reason, part);
  }
}
