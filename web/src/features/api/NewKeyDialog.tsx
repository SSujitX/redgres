import { useEffect, useId, useRef, useState, type RefObject } from "react";
import { createApiKey, errorMessage, type ApiKey } from "../../api/apiKeys";
import { fetchChangeSwitches, type ChangeSwitch } from "../../api/settings";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog from "../../components/Dialog";
import { EngineMark } from "../../components/icons";
import PasswordField from "../../components/PasswordField";
import { formatDay } from "../../text/auditText";
import { lockoutMessage } from "../auth/LockoutText";
import { useLockout } from "../auth/useLockout";
import { actions, consequences, serverRights, services } from "./rights";

const spans = [7, 30, 90, 180, 365];
const day = 24 * 60 * 60 * 1000;
const notMade = "The key could not be made.";
const nameShape = /^[A-Za-z0-9](?:[A-Za-z0-9 ._-]{0,58}[A-Za-z0-9])?$/;
const nameTaken = "Another key has this name.";

type NewKeyDialogProps = {
  csrf: string;
  /** Names of the keys that still work. An expired one gives its name free. */
  taken: readonly string[];
  returnFocusRef: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onMade: (key: ApiKey, secret: string) => void;
};

/** `name` comes without the spaces around it: whoever types on after one has made no mistake. */
function nameProblem(name: string, taken: readonly string[], finished: boolean): string {
  if (name === "") {
    return "";
  }
  if (taken.some((other) => other.toLowerCase() === name.toLowerCase())) {
    return nameTaken;
  }
  if (name.length > 60) {
    return "Use at most 60 characters.";
  }
  return nameShape.test(finished ? name : name.replace(/[._-]+$/, ""))
    ? ""
    : "Use letters, digits, spaces, dots, dashes and underscores. Begin and end with a letter or digit.";
}

export default function NewKeyDialog({ csrf, taken, returnFocusRef, onCancel, onMade }: NewKeyDialogProps) {
  const id = useId();
  const nameRef = useRef<HTMLInputElement>(null);
  const [name, setName] = useState("");
  /** The reader went on to the next field. */
  const [left, setLeft] = useState(false);
  const [refusedName, setRefusedName] = useState("");
  const [chosen, setChosen] = useState<readonly string[]>(["postgres.read", "redis.read"]);
  const [days, setDays] = useState(90);
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [switches, setSwitches] = useState<ChangeSwitch[] | null>(null);
  const lockout = useLockout(() => setError(""));

  useEffect(() => {
    const controller = new AbortController();
    fetchChangeSwitches({ signal: controller.signal }).then(
      (result) => {
        if (!controller.signal.aborted && result.status === 200 && Array.isArray(result.body.switches)) {
          setSwitches(result.body.switches);
        }
      },
      () => {},
    );
    return () => controller.abort();
  }, []);

  function toggle(capability: string) {
    setChosen((current) =>
      current.includes(capability) ? current.filter((item) => item !== capability) : [...current, capability],
    );
  }

  const typed = name.trim();
  const problem = nameProblem(typed, [...taken, ...(refusedName ? [refusedName] : [])], left);
  const ends = formatDay(new Date(Date.now() + days * day).toISOString());

  async function make() {
    setError("");
    lockout.clear();
    setSubmitting(true);
    try {
      const result = await createApiKey(csrf, {
        name: typed,
        capabilities: [...chosen],
        expires_in_days: days,
        owner_password: password,
      });
      if (result.status === 201 && result.body.key && result.body.secret) {
        onMade(result.body.key, result.body.secret);
        return;
      }
      if (result.body.error?.fields?.name === "taken") {
        setRefusedName(typed);
        nameRef.current?.focus();
      } else if (result.body.error?.code === "reauth_required") {
        setPassword("");
        setError(wrongOwnerPassword);
      } else {
        setError(errorMessage(result.body, notMade));
        if (result.status === 429) {
          lockout.start(result.retryAfter);
        }
      }
    } catch {
      setError(notMade);
    }
    setSubmitting(false);
  }

  return (
    <Dialog
      title="New key"
      wide
      intro="For one script or one assistant. Its rights cannot be changed later; make another key instead."
      confirmLabel="Make the key"
      incomplete={lockout.locked || !nameShape.test(typed) || problem !== "" || password === ""}
      submitting={submitting}
      error={lockout.locked ? lockoutMessage(error) : error}
      errorWait={lockout.locked ? lockout.text : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void make()}
    >
      <div className="key-form dialog-scroll">
        <div>
          <div className="field-stack">
            <label htmlFor={`${id}-name`}>Name</label>
            <input
              ref={nameRef}
              id={`${id}-name`}
              name="key_name"
              autoComplete="off"
              spellCheck={false}
              autoCorrect="off"
              value={name}
              readOnly={submitting}
              aria-invalid={problem !== "" || undefined}
              aria-describedby={`${id}-name-hint`}
              onChange={(event) => setName(event.target.value)}
              onBlur={() => setLeft(true)}
            />
            {problem ? (
              <p id={`${id}-name-hint`} className="field-problem" role="alert">
                {problem}
              </p>
            ) : (
              <p id={`${id}-name-hint`} className="field-hint">
                Who uses it and where, such as claude laptop. Audit names it beside every change it makes.
              </p>
            )}
          </div>

          <fieldset className="key-rights" disabled={submitting}>
            <legend>What it may do</legend>
            <table>
              <thead>
                <tr>
                  <td />
                  {services.map((service) => (
                    <th key={service.id} scope="col">
                      <EngineMark service={service.id} size={14} />
                      {service.label}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {actions.map((action) => (
                  <tr key={action.id}>
                    <th scope="row">
                      {action.label}{" "}
                      <span id={`${id}-${action.id}`}>{action.about}</span>
                    </th>
                    {services.map((service) => {
                      const capability = `${service.id}.${action.id}`;
                      return (
                        <td key={service.id}>
                          <label>
                            <input
                              type="checkbox"
                              aria-label={`${action.label}, ${service.label}`}
                              aria-describedby={`${id}-${action.id}`}
                              checked={chosen.includes(capability)}
                              onChange={() => toggle(capability)}
                            />
                          </label>
                        </td>
                      );
                    })}
                  </tr>
                ))}
              </tbody>
            </table>
            <div className="key-rights-server">
              {serverRights.map((right) => (
                <label key={right.capability}>
                  <input
                    type="checkbox"
                    checked={chosen.includes(right.capability)}
                    onChange={() => toggle(right.capability)}
                  />
                  {right.label}
                </label>
              ))}
            </div>
            <p className="field-hint">Every key can also see the state of the services, the backups and the switches.</p>
          </fieldset>
        </div>
        <div>
          <fieldset className="key-span" disabled={submitting}>
            <legend>Ends after this many days</legend>
            <div className="segmented">
              {spans.map((span) => (
                <label key={span}>
                  <input
                    type="radio"
                    name={`${id}-days`}
                    checked={days === span}
                    aria-label={`${span} days`}
                    aria-describedby={`${id}-ends`}
                    onChange={() => setDays(span)}
                  />
                  {span}
                </label>
              ))}
            </div>
            <p id={`${id}-ends`} className="field-hint">
              On {ends}. You can delete it at any time before.
            </p>
          </fieldset>

          <ul className="form-warning key-consequence" aria-label="What follows from that" aria-live="polite">
            {consequences(chosen, switches).map((text) => (
              <li key={text}>{text}</li>
            ))}
          </ul>
          <PasswordField value={password} submitting={submitting} onChange={setPassword} />
        </div>
      </div>
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </Dialog>
  );
}
