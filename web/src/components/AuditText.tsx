import { auditActionName, auditOutcomeName, formatMinute, formatUtc, keyOfActor } from "../text/auditText";
import { displayText } from "../text/displayText";
import AddressText from "./AddressText";
import NameText from "./NameText";

type RecordedValue = {
  value: string;
  /** A name to copy or compare. */
  identifier?: boolean;
  /** An IP address, which breaks in fewer places than a name. */
  address?: boolean;
};

export function IsolatedText({ value, identifier, address }: RecordedValue) {
  return identifier || address ? (
    <span className="bidi-isolate identifier">
      {address ? <AddressText value={value} /> : <NameText value={value} />}
    </span>
  ) : (
    <span className="bidi-isolate">{displayText(value)}</span>
  );
}

export function RecordedText({ value, identifier, address }: RecordedValue) {
  if (value.trim() === "") {
    return (
      <span className={identifier || address ? "bidi-isolate identifier" : "bidi-isolate"}>
        —<span className="visually-hidden"> Not recorded</span>
      </span>
    );
  }
  return <IsolatedText value={value} identifier={identifier} address={address} />;
}

/** `brief` leaves out the seconds. The whole time is in the title. */
export function WhenStamp({ value, brief = false }: { value: string; brief?: boolean }) {
  if (value.trim() === "") {
    return <RecordedText value="" />;
  }
  const raw = displayText(value);
  return (
    <time className="bidi-isolate when" dateTime={raw} title={raw}>
      {brief ? formatMinute(raw) : formatUtc(raw)}
      {/* Never alone on a line. */}
      {"\u00A0UTC"}
    </time>
  );
}

/** The owner by name, or the API key, which the server records as `key NAME`. */
export function ActorText({ value, action }: { value: string; action: string }) {
  const key = keyOfActor(value, action);
  return key === null ? (
    <RecordedText value={value} identifier />
  ) : (
    <span className="actor-key">
      API key <IsolatedText value={key} />
    </span>
  );
}

/** The action in words, with the stored name next to it for searching the logs. */
export function ActionText({ value }: { value: string }) {
  if (value.trim() === "") {
    return <RecordedText value="" />;
  }
  const name = auditActionName(value);
  return (
    <span className="action-text">
      {name ? <span className="action-name">{name}</span> : null}
      <span className="bidi-isolate identifier">{displayText(value)}</span>
    </span>
  );
}

export function OutcomeText({ value }: { value: string }) {
  if (value.trim() === "") {
    return <RecordedText value="" />;
  }
  // Without an answer nobody knows yet whether it worked, as while it runs.
  const kind = value === "success" ? "ok" : value === "started" || value === "no_answer" ? "started" : "failed";
  return <span className={`outcome outcome-${kind} bidi-isolate`}>{displayText(auditOutcomeName(value))}</span>;
}
