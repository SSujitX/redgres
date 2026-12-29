import { useEffect, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchRedisRefused, type RedisRefusal } from "../../api/redis";
import LoadProblem from "../../components/LoadProblem";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { sinceThen } from "../server/words";
import { commandText } from "./commandText";

const missing = "what it refused cannot be shown";

type RefusedLatelyProps = {
  username: string;
  /** Left out while the permissions cannot be changed now. */
  onAllow?: (command: string, opener: HTMLButtonElement) => void;
  /** Opens the article at the settings for a prefix. */
  onPrefixHelp: () => void;
};

type View = { kind: "loading" } | { kind: "error"; copy: string } | { kind: "ok"; refused: RedisRefusal[] };

function Name({ value }: { value: string }) {
  return <span className="bidi-isolate identifier">{displayText(value)}</span>;
}

/** A pattern of channels below the prefix. Redis wants it in the rules of the user as it is. */
function isPattern({ reason, command, below_prefix }: RedisRefusal) {
  return reason === "channel" && command === "psubscribe" && below_prefix === true;
}

/** Why a name was refused. */
function nameProblem(refusal: RedisRefusal) {
  const kind = refusal.reason === "key" ? "a key" : "a channel";
  if (isPattern(refusal)) {
    return " for a pattern of channels that is not in its rules";
  }
  return refusal.below_prefix ? ` for ${kind} that its rules do not allow` : ` for ${kind} outside its prefix`;
}

/** One refusal as a sentence, for somebody who knows the application and not Redis. */
function What({ refusal }: { refusal: RedisRefusal }) {
  const { reason, command = "", name_start = "", printable, in_script } = refusal;
  if (reason === "auth") {
    return "A sign-in with a wrong password, or while the user was disabled";
  }
  const name = printable === false || name_start === "" ? "" : name_start;
  return (
    <>
      {command === "" ? "A command" : <Name value={commandText(command)} />}
      {in_script ? " in a script" : ""}
      {reason === "command" ? (
        refusal.can_allow ? (
          " is not among its commands"
        ) : (
          " stays closed to every application"
        )
      ) : (
        <>
          {nameProblem(refusal)}
          {name === "" ? null : (
            <>
              : <Name value={name} />
            </>
          )}
        </>
      )}
    </>
  );
}

/** What Redis refused this user, so that nobody has to look for NOPERM in the log of an application. */
export default function RefusedLately({ username, onAllow, onPrefixHelp }: RefusedLatelyProps) {
  const [view, setView] = useState<View>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    fetchRedisRefused(username, { signal: controller.signal }).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200 && Array.isArray(result.body.refused)) {
          setView({ kind: "ok", refused: result.body.refused });
        } else {
          setView({ kind: "error", copy: loadMessage(result, missing) });
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setView({ kind: "error", copy: loadMessage(null, missing) });
        }
      },
    );
    return () => controller.abort();
  }, [username, attempt]);

  const refused = view.kind === "ok" ? view.refused : [];
  return (
    <section className="acl-rules" aria-label="Refused lately" tabIndex={-1}>
      <div className="acl-rules-head">
        <h3>Refused lately</h3>
        {refused.length > 0 ? <span className="muted-copy">Redis remembers only the last ones</span> : null}
      </div>
      {view.kind === "loading" ? (
        <p className="muted-copy" role="status">
          Loading.
        </p>
      ) : null}
      {view.kind === "error" ? (
        <LoadProblem
          text={view.copy}
          onRetry={() => {
            setView({ kind: "loading" });
            setAttempt((count) => count + 1);
          }}
        />
      ) : null}
      {view.kind === "ok" && refused.length === 0 ? <p className="muted-copy">Nothing was refused.</p> : null}
      {refused.length > 0 ? (
        <ul className="refused-list">
          {refused.map((refusal, index) => (
            <li key={index}>
              <p>
                <What refusal={refusal} />
              </p>
              <p className="refused-when">
                {countOf(refusal.count ?? 1, "time")}, last {sinceThen(refusal.last_at ?? "")}
              </p>
              {refusal.reason === "command" && refusal.can_allow && onAllow ? (
                <button
                  type="button"
                  className="text-button"
                  aria-label={`Allow ${commandText(refusal.command ?? "")}`}
                  onClick={(event) => onAllow(refusal.command ?? "", event.currentTarget)}
                >
                  Allow
                </button>
              ) : null}
            </li>
          ))}
        </ul>
      ) : null}
      {refused.some(isPattern) ? (
        <p className="refused-help">
          Redis allows a pattern only when exactly this one stands in the rules of the user, and Redgres knows only a few. For Socket.IO and Bull there is
          another way.{" "}
          <button type="button" className="doc-link" onClick={onPrefixHelp}>
            What to do
          </button>
        </p>
      ) : null}
      {refused.some(({ reason, below_prefix }) => (reason === "key" || reason === "channel") && !below_prefix) ? (
        <p className="refused-help">
          The application does not put the prefix in front of every name.{" "}
          <button type="button" className="doc-link" onClick={onPrefixHelp}>
            Where to set it
          </button>
        </p>
      ) : null}
    </section>
  );
}
