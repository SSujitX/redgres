import { useEffect, useRef, useState } from "react";
import { errorMessage, loadMessage, noAnswer, sessionExpired } from "../../api/client";
import { clearRedisUserKeys, fetchRedisUserKeys } from "../../api/redis";
import DestructiveDialog, { wrongOwnerPassword } from "../../components/DestructiveDialog";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { displayText } from "../../text/displayText";
import { formatSize } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";
import { useChangeSwitches } from "../data/useChangeSwitches";

const missing = "its keys cannot be counted";
/** Thousands of users can have the same prefix. */
const othersShown = 5;

export type UserKeys = {
  /** `shop:`, without the star. */
  prefix: string;
  keys: number;
  bytes: number;
  /** False when there was no time to see every key, so there can be more. */
  complete: boolean;
  databases: number[];
  others: string[];
};

export type UserKeysView =
  | { kind: "loading" }
  /** The user has no prefix of its own, or nobody changes it here: there is nothing to count. */
  | { kind: "none" }
  | { kind: "error"; copy: string }
  | { kind: "ok"; found: UserKeys };

/** Counts the keys of a user while its page is open. Null while there is no user to ask for. */
export function useUserKeys(username: string | null) {
  /** `found` stays while the keys are counted again, so what was said about them stays too. */
  const [answer, setAnswer] = useState<{ of: string; view: UserKeysView; found: UserKeys | null } | null>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (username === null) {
      return;
    }
    const controller = new AbortController();
    const set = (view: UserKeysView) => {
      if (!controller.signal.aborted) {
        setAnswer((before) => ({
          of: username,
          view,
          found: view.kind === "ok" ? view.found : before?.of === username ? before.found : null,
        }));
      }
    };
    fetchRedisUserKeys(username, { signal: controller.signal }).then(
      (result) => {
        const { prefix, keys = 0, bytes = 0, complete, databases = [], others = [] } = result.body;
        if (result.status === 200 && typeof prefix === "string") {
          set({ kind: "ok", found: { prefix, keys, bytes, complete: complete !== false, databases, others } });
        } else if ([401, 403, 404, 409].includes(result.status)) {
          set({ kind: "none" });
        } else {
          set({ kind: "error", copy: loadMessage(result, missing) });
        }
      },
      () => set({ kind: "error", copy: loadMessage(null, missing) }),
    );
    return () => controller.abort();
  }, [username, attempt]);

  const known = answer !== null && answer.of === username ? answer : null;
  const view: UserKeysView = username === null ? { kind: "none" } : (known?.view ?? { kind: "loading" });
  return {
    view,
    /** The last count of this user. */
    found: known?.found ?? null,
    again: () => {
      setAnswer((before) => before && { ...before, view: { kind: "loading" } });
      setAttempt((count) => count + 1);
    },
  };
}

/** "1,204 keys", or that there are more than could be counted in time. */
function howMany({ keys, complete }: UserKeys): string {
  return `${complete ? "" : "at least "}${countOf(keys, "key")}`;
}

/** What the keys of a user take, as the third fact of its page. */
export function StoredKeys({ view, onRetry }: { view: UserKeysView; onRetry: () => void }) {
  if (view.kind === "none") {
    return null;
  }
  const found = view.kind === "ok" ? view.found : null;
  const elsewhere = found?.databases.filter((number) => number !== 0) ?? [];
  return (
    <div>
      <dt>Stored</dt>
      <dd>
        {view.kind === "loading" ? (
          <>
            <span className="visually-hidden" role="status">
              Counting keys.
            </span>
            <span className="loading-line acl-count-loading" aria-hidden="true" />
          </>
        ) : null}
        {view.kind === "error" ? (
          <>
            <span className="acl-fact-note">{view.copy}</span>
            <button type="button" className="link-button acl-show-keys" onClick={onRetry}>
              Try again
            </button>
          </>
        ) : null}
        {found ? (
          <>
            <span className="acl-fact metric">{found.keys === 0 && found.complete ? "No keys" : howMany(found).replace(/^a/, "A")}</span>
            <span className="acl-fact-note">
              {[
                // Only those that were counted.
                found.keys > 0 ? `${found.complete ? "About" : "These take about"} ${formatSize(found.bytes)} of memory.` : "",
                found.complete ? "" : "Redis holds so many keys that the count stopped after two seconds.",
                elsewhere.length > 0 ? `Some are in database ${elsewhere.join(" and ")}. The page Keys shows database 0.` : "",
              ]
                .filter(Boolean)
                .join(" ")}
            </span>
          </>
        ) : null}
      </dd>
    </div>
  );
}

type DeleteKeysRowProps = {
  csrf: string;
  username: string;
  found: UserKeys;
  /** Something else runs. */
  disabled: boolean;
  /** Some or all are gone, so the count is old. */
  onDeleted: () => void;
};

/** Deletes every key of a user, after its prefix and the owner's password were typed. */
export function DeleteKeysRow({ csrf, username, found, disabled, onDeleted }: DeleteKeysRowProps) {
  const permissions = useChangeSwitches(csrf);
  const [open, setOpen] = useState(false);
  const [confirmation, setConfirmation] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [done, setDone] = useState("");
  const buttonRef = useRef<HTMLButtonElement | null>(null);
  const abort = useRef<AbortController | null>(null);

  useEffect(() => () => abort.current?.abort(), []);

  function close() {
    setOpen(false);
    setConfirmation("");
    setPassword("");
    setError("");
  }

  async function send() {
    const controller = new AbortController();
    abort.current = controller;
    setSubmitting(true);
    setError("");
    try {
      const result = await clearRedisUserKeys(username, csrf, confirmation, password, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      setPassword("");
      if (result.status === 200) {
        const deleted = countOf(result.body.deleted ?? 0, "key");
        close();
        setDone(result.body.complete === false ? `${deleted} deleted. There was no time for the rest, so delete once more.` : `${deleted} deleted.`);
        onDeleted();
        return;
      }
      setError(
        result.status === 401 ? sessionExpired : result.body.error?.code === "reauth_required" ? wrongOwnerPassword : errorMessage(result.body, noAnswer),
      );
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      setPassword("");
      setError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setSubmitting(false);
      }
    }
  }

  const closed = permissions.state("redis_key_delete") === "server-off";
  const nothing = found.keys === 0 && found.complete;
  return (
    <div className="danger-zone-row">
      <div>
        <h3>Delete its keys</h3>
        <p>
          {closed
            ? "This server does not allow it."
            : nothing && !done
              ? "This user has no keys."
              : "Everything this user stored. The user and its password stay."}
        </p>
        {done ? <p role="status">{done}</p> : null}
      </div>
      <button
        ref={buttonRef}
        type="button"
        className="danger-button"
        disabled={disabled || closed || nothing}
        onClick={() =>
          permissions.withPermission("redis_key_delete", buttonRef.current, () => {
            setDone("");
            setOpen(true);
          })
        }
      >
        Delete keys
      </button>
      {permissions.dialog}
      {open ? (
        <DestructiveDialog
          title="Delete all keys of this user?"
          intro={
            <>
              This deletes {howMany(found)}: all that start with <span className="bidi-isolate identifier">{displayText(found.prefix)}</span>. An application
              that is running can store new ones at once. {cannotBeUndone}
            </>
          }
          nameLabel="Confirm key prefix"
          name={found.prefix}
          confirmLabel="Delete keys"
          confirmation={confirmation}
          password={password}
          error={error}
          submitting={submitting}
          returnFocusRef={buttonRef}
          onConfirmationChange={setConfirmation}
          onPasswordChange={setPassword}
          onCancel={() => {
            if (!submitting) {
              close();
            }
          }}
          onConfirm={() => void send()}
        >
          {found.others.length > 0 ? (
            <p className="form-warning">
              {found.others.length === 1 ? "Another user uses" : "Other users use"} some of these keys too:{" "}
              <span className="bidi-isolate identifier">{found.others.slice(0, othersShown).map(displayText).join(", ")}</span>
              {found.others.length > othersShown ? ` and ${countOf(found.others.length - othersShown, "more", "more")}` : null}
            </p>
          ) : null}
        </DestructiveDialog>
      ) : null}
    </div>
  );
}
