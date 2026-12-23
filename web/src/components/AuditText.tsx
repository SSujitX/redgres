import { auditActionName, auditOutcomeName, formatMinute, formatUtc, keyOfActor } from "../text/auditText";
import { displayText } from "../text/displayText";
import NameText from "./NameText";

export function IsolatedText({ value, identifier }: { value: string; identifier?: boolean }) {
  return identifier ? (
    <span className="bidi-isolate identifier">
      <NameText value={value} />
    </span>
  ) : (
    <span className="bidi-isolate">{displayText(value)}</span>
  );
}

export function RecordedText({ value, identifier }: { value: string; identifier?: boolean }) {
  if (value.trim() === "") {
    return (
      <span className={identifier ? "bidi-isolate identifier" : "bidi-isolate"}>
        —<span className="visually-hidden"> Not recorded</span>
      </span>
    );
  }
  return <IsolatedText value={value} identifier={identifier} />;
}

/** `brief` leaves out the seconds. The whole time is in the title. */
export function WhenStamp({ value, brief = false }: { value: string; brief?: boolean }) {
  if (value.trim() === "") {
    return <RecordedText value="" />;
  }
  const raw = displayText(value);
  return (
    <time className="bidi-isolate when" dateTime={raw} title={raw}>
      {brief ? formatMinute(raw) : formatUtc(raw)} UTC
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
