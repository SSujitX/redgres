import { useId, useState, type ReactNode, type RefObject } from "react";
import { saveWay, type AlertWay, type AlertsAnswer, type WayInput, type WayKind } from "../../api/alerts";
import { isPrivateConnection } from "../../connection";
import type { SectionId } from "../../nav";
import BackupDialog from "../backups/BackupDialog";
import { NotEncrypted } from "../backups/BackupParts";
import { kinds } from "./alertText";
import Field from "./Field";
import OwnNetwork from "./OwnNetwork";
import { useFields } from "./useFields";

type WayDialogProps = {
  csrf: string;
  /** The way to change. Without one it is a new one. */
  way?: AlertWay;
  returnFocusRef: RefObject<HTMLElement | null>;
  onNavigate: (id: SectionId) => void;
  onSaved: (answer: AlertsAnswer) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

const ports: [port: number, label: string][] = [
  [587, "587, the usual one"],
  [465, "465"],
  [2525, "2525, when the others are blocked"],
];

/** Whoever knows the name of a topic can read it, so nobody may guess it. */
function newTopic(): string {
  const letters = "abcdefghijkmnpqrstuvwxyz23456789";
  return `https://ntfy.sh/server-${Array.from(crypto.getRandomValues(new Uint8Array(12)), (byte) => letters[byte % letters.length]).join("")}`;
}

/** What to do at the other side first. */
const steps: Partial<Record<WayKind, ReactNode>> = {
  telegram: (
    <ol className="way-steps">
      <li>
        In Telegram, write <code>/newbot</code> to @BotFather. After two questions it answers with a token.
      </li>
      <li>Open your new bot, press Start, and enter the token here.</li>
    </ol>
  ),
  discord: (
    <ol className="way-steps">
      <li>In Discord, open the settings of the channel, then Integrations, then Webhooks.</li>
      <li>Choose New Webhook, then Copy Webhook URL, and enter it here.</li>
    </ol>
  ),
  slack: (
    <ol className="way-steps">
      <li>
        At{" "}
        <a href="https://api.slack.com/apps" target="_blank" rel="noreferrer">
          api.slack.com/apps
        </a>
        , make an app for your workspace and turn on Incoming Webhooks.
      </li>
      <li>Choose Add New Webhook to Workspace, choose the channel, and enter the address here.</li>
    </ol>
  ),
  ntfy: (
    <ol className="way-steps">
      <li>
        Install the app ntfy on your phone, or open{" "}
        <a href="https://ntfy.sh/app" target="_blank" rel="noreferrer">
          ntfy.sh/app
        </a>
        .
      </li>
      <li>Subscribe there to the topic, which is the last part of the address below.</li>
    </ol>
  ),
};

/** Adds a way for the messages, or changes one. The page sends a test right after. */
export default function WayDialog({ csrf, way, returnFocusRef, onNavigate, onSaved, onOutdated, onCancel }: WayDialogProps) {
  const id = useId();
  const [kind, setKind] = useState<WayKind>(way?.kind ?? "email");
  const [port, setPort] = useState(way?.port ?? 587);
  const [ownNetwork, setOwnNetwork] = useState(way?.own_network ?? false);
  const [topic] = useState(newTopic);
  const form = useFields(kind);
  const { entered, clear } = form;
  const encrypted = isPrivateConnection();

  const user = entered.user ?? way?.user ?? "";
  const values: Record<string, string> = {
    host: way?.host ?? "",
    to: way?.to ?? "",
    // Most often the mailbox is the sender, so nobody types it twice.
    from: way?.from ?? (user.includes("@") ? user : ""),
    chat: way?.chat ?? "",
    address: kind === "ntfy" && !way ? topic : "",
    password: "",
    token: "",
    ...entered,
    user,
  };
  const { host, to, from, chat, address, password, token } = values;
  const asksNetwork = /^http:\/\//i.test(address) || (address === "" && way?.own_network === true);

  function input(): WayInput {
    switch (kind) {
      case "email":
        return { kind, host, port, user, password, from, to };
      case "telegram":
        return { kind, token, chat };
      case "ntfy":
        return { kind, address, token, own_network: asksNetwork && ownNetwork };
      case "web":
        return { kind, address, own_network: asksNetwork && ownNetwork };
      default:
        return { kind, address };
    }
  }

  /** A secret is not shown again. It stays unless another one is entered. */
  const keeps = (stored: string | undefined) => (stored ? `Leave it empty to keep ${stored}.` : undefined);
  const needed = kind === "email" ? [host, user, from, to, way ? "stored" : password] : way ? [] : [kind === "telegram" ? token : address];

  return (
    <BackupDialog<AlertsAnswer>
      title={way ? `Change ${kind === "email" ? "the e-mail" : kind === "web" ? "the web address" : kinds[kind].name}` : "Where Redgres writes to"}
      confirm="Save and send a test"
      incomplete={needed.includes("")}
      refusal={encrypted ? undefined : <NotEncrypted go={{ onNavigate }} />}
      returnFocusRef={returnFocusRef}
      send={(ownerPassword) => saveWay(way?.id ?? "", input(), ownerPassword, csrf)}
      onFields={form.show}
      onDone={onSaved}
      onOutdated={onOutdated}
      onCancel={onCancel}
    >
      {(submitting) => {
        if (!encrypted) {
          return null;
        }
        const field = (name: string) => ({ ...form.field(name, submitting), value: values[name] });
        return (
          <div ref={form.ref} className="way-form">
            {way ? null : (
              <div className="field-stack">
                <label htmlFor={`${id}-kind`}>Way</label>
                <select
                  id={`${id}-kind`}
                  data-autofocus
                  value={kind}
                  aria-disabled={submitting || undefined}
                  aria-describedby={`${id}-about`}
                  onChange={(event) => {
                    if (!submitting) {
                      setKind(event.target.value as WayKind);
                      clear();
                    }
                  }}
                >
                  {Object.entries(kinds).map(([value, { name }]) => (
                    <option key={value} value={value}>
                      {name}
                    </option>
                  ))}
                </select>
                <p id={`${id}-about`} className="field-hint">
                  {kinds[kind].about}
                </p>
              </div>
            )}
            {way ? null : steps[kind]}
            {kind === "email" ? (
              <>
                <Field {...field("to")} inputMode="email" label="Write to" />
                <Field
                  {...field("host")}
                  label="Mail server"
                  hint="Such as smtp.gmail.com. Your mail service calls it SMTP, or the server for outgoing mail."
                />
                <div className="field-stack">
                  <label htmlFor={`${id}-port`}>Port</label>
                  <select
                    id={`${id}-port`}
                    value={port}
                    aria-disabled={submitting || undefined}
                    onChange={(event) => submitting || setPort(Number(event.target.value))}
                  >
                    {ports.map(([value, label]) => (
                      <option key={value} value={value}>
                        {label}
                      </option>
                    ))}
                  </select>
                </div>
                <Field {...field("user")} inputMode="email" label="User name" hint="Most often the whole e-mail address." />
                <Field
                  {...field("password")}
                  type="password"
                  label="Password of the mailbox"
                  hint={
                    way
                      ? "Leave it empty to keep the stored one. Another server or user name needs it again."
                      : "Gmail and many others want an app password here. You make it in the settings of your account there."
                  }
                />
                <Field {...field("from")} inputMode="email" label="Sender" hint="Most services accept only the address of the mailbox." />
              </>
            ) : null}
            {kind === "telegram" ? (
              <>
                <Field {...field("token")} type="password" label="Token of the bot" hint={keeps(way?.token)} />
                <Field {...field("chat")} label="Chat (optional)" hint="Leave it empty, and Redgres takes the one in which you pressed Start." />
              </>
            ) : null}
            {kind === "discord" || kind === "slack" ? (
              <Field {...field("address")} inputMode="url" label="Address of the webhook" hint={keeps(way?.address)} />
            ) : null}
            {kind === "ntfy" || kind === "web" ? (
              <>
                <Field
                  {...field("address")}
                  inputMode="url"
                  label={kind === "ntfy" ? "Address of the topic" : "Web address"}
                  hint={
                    keeps(way?.address) ??
                    (kind === "ntfy"
                      ? "Whoever knows the name of the topic can read it, so nobody should be able to guess it."
                      : "Redgres sends every message there as JSON. The documentation says what stands in it.")
                  }
                />
                {asksNetwork ? <OwnNetwork checked={ownNetwork} submitting={submitting} onChange={setOwnNetwork} /> : null}
              </>
            ) : null}
            {kind === "ntfy" ? (
              <Field
                {...field("token")}
                type="password"
                label="Access token (optional)"
                hint={keeps(way?.token) ?? "Only for a topic that is protected."}
              />
            ) : null}
          </div>
        );
      }}
    </BackupDialog>
  );
}
