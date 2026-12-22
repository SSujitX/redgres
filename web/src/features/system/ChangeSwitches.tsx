import { useState } from "react";
import type { ChangeKind } from "../../api/settings";
import { permissions as texts, useChangeSwitches } from "../data/useChangeSwitches";

const groups: { title: string; kinds: ChangeKind[] }[] = [
  { title: "PostgreSQL", kinds: ["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop"] },
  { title: "Redis", kinds: ["redis_key_edit", "redis_key_delete"] },
];

/** What this console may do to stored data. Allowing takes the password, taking it back does not. */
export default function ChangeSwitches({ csrf }: { csrf: string }) {
  const changes = useChangeSwitches(csrf);
  const [error, setError] = useState("");

  return (
    <section className="change-switches" aria-labelledby="change-switches-title">
      <h2 id="change-switches-title">Changes to your data</h2>
      <p className="muted-copy">
        What someone signed in here may do to stored data. Everything starts turned off, and turning it on takes your
        password.
      </p>
      {changes.dialog}
      {error || changes.failed ? (
        <p className="form-warning" role="alert">
          {error || "These settings could not be loaded. Refresh to try again."}
        </p>
      ) : null}
      {changes.failed ? null : (
        <div className="change-switch-groups" aria-busy={changes.switches === null}>
          {groups.map((group) => (
            <section key={group.title} aria-label={group.title}>
              <h3>{group.title}</h3>
              <ul>
                {group.kinds.map((kind) => {
                  const found = changes.switches?.find((item) => item.name === kind);
                  const fixed = found?.set_by === "server";
                  return (
                    <li key={kind}>
                      <div>
                        <span id={`switch-${kind}`} className="change-switch-name">
                          {texts[kind].label}
                        </span>
                        <p id={`switch-${kind}-about`} className="muted-copy">
                          {fixed ? `${found?.allowed ? "Turned on" : "Turned off"} in the settings of this server.` : texts[kind].about}
                        </p>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        className="switch"
                        aria-checked={found?.allowed === true}
                        aria-labelledby={`switch-${kind}`}
                        aria-describedby={`switch-${kind}-about`}
                        disabled={!found || fixed}
                        onClick={(event) => {
                          setError("");
                          if (found?.allowed) {
                            void changes.turnOff(kind).then(setError);
                          } else {
                            changes.withPermission(kind, event.currentTarget, () => {});
                          }
                        }}
                      >
                        <span />
                      </button>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
        </div>
      )}
    </section>
  );
}
