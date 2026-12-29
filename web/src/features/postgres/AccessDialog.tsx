import { Fragment, useId, useRef, useState, type RefObject } from "react";
import { errorMessage } from "../../api/client";
import { parsePostgresAccess, setPostgresAccess, withoutFirewall, type PostgresAccess } from "../../api/postgresAccess";
import AddressText from "../../components/AddressText";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import NameField from "../../components/NameField";
import PasswordField from "../../components/PasswordField";
import {
  containerNetworks,
  everyAddress,
  hostProblem,
  isEveryAddress,
  isIpv6,
  readSources,
  shortSource,
  sourcesProblem,
} from "./addresses";

export const notSent = "Redgres did not answer, so the request may not have arrived.";

/** What was entered, for the next attempt. The password is not part of it. */
export type AccessDraft = { address: string; list: string };

type AccessDialogProps = {
  csrf: string;
  state: PostgresAccess;
  draft: AccessDraft | null;
  returnFocusRef: RefObject<HTMLElement | null>;
  onSent: (state: PostgresAccess, draft: AccessDraft) => void;
  onCancel: () => void;
};

/** What the list of addresses does not do on this server. */
export function NoFirewall() {
  return (
    <>
      Redgres found no active firewall on this server. PostgreSQL itself turns away every other address, but they can reach
      the ports.
    </>
  );
}

/** The fact to know before confirming: it interrupts every application for a moment. */
export function RestartNote({ pooled }: { pooled: boolean }) {
  return (
    <p className="form-warning">
      {pooled ? "PostgreSQL and PgBouncer restart." : "PostgreSQL restarts."} Every open connection breaks for some seconds,
      on this server too.
    </p>
  );
}

function firstList(state: PostgresAccess): string {
  return isEveryAddress(state.sources) ? "" : state.sources.map(shortSource).join("\n");
}

/** Opens PostgreSQL to other computers, or changes who may connect. */
export default function AccessDialog({ csrf, state, draft, returnFocusRef, onSent, onCancel }: AccessDialogProps) {
  const id = useId();
  // With a domain the server puts its name into the URLs, whatever is entered here.
  const byDomain = state.certificate === "trusted" && state.suggested_address !== "";
  const [address, setAddress] = useState(
    byDomain ? state.suggested_address : (draft?.address ?? (state.address || state.suggested_address)),
  );
  // "Every address" is never chosen already, also when it is what applies now.
  const [everyone, setEveryone] = useState(false);
  const [first] = useState(draft?.list ?? firstList(state));
  const [list, setList] = useState(first);
  const [password, setPassword] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  /** A field is judged once it was left, or once it was sent. Half an address is no mistake. */
  const [judged, setJudged] = useState({ address: false, list: false });
  const [refused, setRefused] = useState({ address: "", list: "" });
  const addressRef = useRef<HTMLInputElement | null>(null);
  const listRef = useRef<HTMLTextAreaElement | null>(null);

  const sources = readSources(list);
  const problems = {
    address: hostProblem(address.trim()) || refused.address,
    list: everyone ? "" : sourcesProblem(sources) || refused.list,
  };
  const addressShown = judged.address ? problems.address : "";
  const listShown = judged.list ? problems.list : "";
  const offers = [
    { label: "Your address", adds: [state.your_address] },
    { label: "Containers on this server", adds: containerNetworks },
  ]
    .map(({ label, adds }) => ({ label, adds: adds.filter((source) => source !== "" && !sources.includes(source)) }))
    .filter((offer) => offer.adds.length > 0);
  const otherFamily = isIpv6(state.your_address) && !isIpv6(address.trim());

  function focusProblem(fields: { address: string; list: string }) {
    (fields.address ? addressRef : listRef).current?.focus();
  }

  /** While a request runs nothing changes, and the choice keeps its focus. */
  function choose(every: boolean) {
    if (!submitting) {
      setEveryone(every);
    }
  }

  function add(more: string[]) {
    if (submitting) {
      return;
    }
    setRefused((now) => ({ ...now, list: "" }));
    setList((now) => [...readSources(now), ...more].join("\n"));
    // The button leaves with what it added.
    listRef.current?.focus();
  }

  async function send() {
    if (problems.address || problems.list) {
      setJudged({ address: true, list: true });
      focusProblem(problems);
      return;
    }
    setSubmitting(true);
    setError("");
    try {
      const result = await setPostgresAccess(
        {
          open: true,
          address: address.trim(),
          sources: everyone ? everyAddress : sources,
          owner_password: password,
        },
        csrf,
      );
      if (result.status === 202) {
        onSent(parsePostgresAccess(result.body.access) ?? { ...state, applying: true, failed: "" }, { address, list });
        return;
      }
      const message = errorMessage(result.body, notSent);
      const fields = result.status === 400 ? (result.body.error?.fields ?? {}) : {};
      if ("address" in fields || "sources" in fields) {
        const reasons = { address: "address" in fields ? message : "", list: "sources" in fields ? message : "" };
        setRefused(reasons);
        setJudged({ address: true, list: true });
        focusProblem(reasons);
      } else {
        setError(result.body.error?.code === "reauth_required" ? wrongOwnerPassword : message);
      }
    } catch {
      setError(notSent);
    }
    setPassword("");
    setSubmitting(false);
  }

  return (
    <Dialog
      title={state.open ? "Change access from other computers" : "Open access from other computers"}
      intro={
        !state.open
          ? "Programs there can then sign in as a project user, always encrypted. Administrators cannot sign in from outside."
          : isEveryAddress(state.sources)
            ? "Every address may connect now. Say who may from now on."
            : undefined
      }
      confirmLabel={state.open ? "Change access" : "Open access"}
      multiline={!everyone}
      incomplete={password === "" || address.trim() === "" || (!everyone && sources.length === 0)}
      submitting={submitting}
      error={error}
      unsaved={readSources(list).join() === readSources(first).join() ? "" : "The addresses you entered would be lost."}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void send()}
    >
      <div
        className={byDomain ? "field-stack access-domain" : "field-stack"}
        onBlur={() => setJudged((now) => ({ ...now, address: address.trim() !== "" }))}
      >
        <NameField
          label="Address of this server"
          name="address"
          hint={
            byDomain
              ? "Your domain decides it. The connection URLs will name it."
              : "What other computers call it. The connection URLs will name it."
          }
          value={address}
          onChange={(value) => {
            setAddress(value);
            setRefused((now) => ({ ...now, address: "" }));
          }}
          problem={addressShown}
          inputRef={addressRef}
          required
          readOnly={byDomain || submitting}
        />
      </div>
      <fieldset className="access-who">
        <legend>Who may connect</legend>
        <div className="preset-choices">
          <label className="preset-choice">
            <input type="radio" name={`${id}-who`} checked={!everyone} onChange={() => choose(false)} />
            <span className="preset-choice-name">Only these addresses</span>
          </label>
          <label className="preset-choice">
            <input
              type="radio"
              name={`${id}-who`}
              checked={everyone}
              aria-describedby={`${id}-everyone`}
              onChange={() => choose(true)}
            />
            <span className="preset-choice-name">Every address</span>
            <span id={`${id}-everyone`} className="preset-choice-purpose" aria-hidden="true">
              Anyone on the internet can then try to sign in. Only the passwords keep them out.
            </span>
          </label>
        </div>
        {everyone ? null : (
          <div className="field-stack">
            <label htmlFor={`${id}-list`}>Addresses, one per line</label>
            <textarea
              ref={listRef}
              id={`${id}-list`}
              name="sources"
              className="identifier-input"
              rows={2}
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              autoCorrect="off"
              data-autofocus={address === "" ? undefined : true}
              value={list}
              readOnly={submitting}
              aria-invalid={listShown ? true : undefined}
              aria-describedby={`${id}-rule`}
              onChange={(event) => {
                setList(event.target.value);
                setRefused((now) => ({ ...now, list: "" }));
              }}
              onBlur={() => setJudged((now) => ({ ...now, list: sources.length > 0 }))}
            />
            <p id={`${id}-rule`} className={listShown ? "field-problem" : "field-hint"} role={listShown ? "alert" : undefined}>
              {listShown || "An IP address, or a network such as 10.0.0.0/8."}
            </p>
            {offers.length > 0 ? (
              <div className="access-offers">
                {offers.map((offer) => (
                  <button
                    key={offer.label}
                    type="button"
                    className="text-button quiet-button"
                    aria-disabled={submitting || undefined}
                    onClick={() => add(offer.adds)}
                  >
                    <Icon name="add" size={16} />
                    <span>
                      {offer.label}
                      {offer.adds.map((source, index) => (
                        <Fragment key={source}>
                          {index > 0 ? " and " : " "}
                          <span className="identifier">
                            <AddressText value={source} />
                          </span>
                        </Fragment>
                      ))}
                    </span>
                  </button>
                ))}
              </div>
            ) : null}
            {otherFamily ? (
              <p className="field-hint">
                Your browser came over IPv6. Programs that reach this server over IPv4 have another address; add that one too.
              </p>
            ) : null}
            {withoutFirewall(state) ? (
              <p className="field-hint">
                <NoFirewall />
              </p>
            ) : null}
          </div>
        )}
      </fieldset>
      {state.open ? (
        <p className="field-hint">Connections from computers that are no longer on the list end.</p>
      ) : (
        <RestartNote pooled={state.pooled_port !== ""} />
      )}
      <PasswordField value={password} submitting={submitting} onChange={setPassword} />
    </Dialog>
  );
}
