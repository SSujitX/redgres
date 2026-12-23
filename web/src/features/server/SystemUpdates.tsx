import { useId, useRef, useState } from "react";
import type { CarePackage, CareScope, CareState } from "../../api/server";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { chosenPackages, downWith, namesOf, restartedBy, restartsSomething, sameStart } from "./careText";
import type { Ask } from "./UpdatesPage";
import { someOf } from "./words";

/** Their package servers, unlike those of the system, have no list of security updates. */
const unmarked = /^(postgresql|libpq|pgbouncer|docker|containerd|cloudflared)/;

/** So many packages show before the rest is asked for. */
const shownPackages = 8;

type SystemUpdatesProps = { state: CareState; os: string; busy: boolean; onAsk: Ask };

/** The updates of the system. The list is what would be installed, with nothing beside it. */
export default function SystemUpdates({ state, os, busy, onAsk }: SystemUpdatesProps) {
  const { packages, package_count, held_back } = state;
  const security = packages.filter((item) => item.security).length;
  const [scope, setScope] = useState<CareScope>("all");
  const [databases, setDatabases] = useState(false);
  const inScope = chosenPackages(packages, scope, true);
  const ordinary = inScope.filter((item) => !restartsSomething(item));
  const restarting = inScope.filter(restartsSomething);
  const chosen = chosenPackages(packages, scope, databases);
  const down = restartedBy(restarting);
  const downNow = databases ? down : [];
  // Beyond what the list holds nobody can count here.
  const cut = package_count > packages.length;
  const name = cut ? "Install the updates" : `Install ${countOf(chosen.length, "update")}`;

  return (
    <section className="care-section" aria-labelledby="care-system">
      <div className="care-head">
        <h2 id="care-system">
          System updates {os ? <small>{os}</small> : null}
        </h2>
        {packages.length > 0 ? (
          <button
            type="button"
            className="primary-button"
            disabled={busy || chosen.length === 0}
            onClick={(event) =>
              onAsk(
                {
                  title: `${name}?`,
                  intro: installIntro(chosen, downNow),
                  confirm: name,
                  request: { action: "update", plan: state.plan, scope, databases },
                },
                event.currentTarget,
              )
            }
          >
            {chosen.length > 0 ? name : "Install updates"}
          </button>
        ) : null}
      </div>

      {state.failed === "not_supported" ? (
        <p className="care-state">Redgres cannot install the updates of this system, or clean it up. Its own package manager can.</p>
      ) : packages.length === 0 ? (
        <p className="care-state">Every package is up to date.</p>
      ) : (
        <>
          {security > 0 && security < packages.length ? (
            <fieldset className="segmented care-scope">
              <legend className="visually-hidden">Which updates</legend>
              {(["all", "security"] as const).map((value) => (
                <label key={value}>
                  <input
                    type="radio"
                    name="care-scope"
                    disabled={busy}
                    checked={scope === value}
                    onChange={() => setScope(value)}
                  />
                  {value === "all" ? "All updates" : "Security only"}
                </label>
              ))}
            </fieldset>
          ) : null}
          {ordinary.length > 0 ? <Packages key={scope} packages={ordinary} label="Updates" /> : null}
          {restarting.length > 0 ? (
            <div className="care-databases">
              <label>
                <input
                  type="checkbox"
                  checked={databases}
                  disabled={busy}
                  onChange={(event) => setDatabases(event.target.checked)}
                />
                <span>
                  Also {restarting.length === 1 ? "the one that restarts" : `the ${restarting.length} that restart`} {namesOf(down)}
                  <small>
                    {down.length === 1 ? "It is" : "They are"} away for up to a minute while the packages are installed.
                    Applications have to connect again.
                  </small>
                </span>
              </label>
              <Packages key={scope} packages={restarting} label={`Updates that restart ${namesOf(down)}`} waiting={!databases} />
            </div>
          ) : null}
          {packages.some((item) => !item.security && unmarked.test(item.name)) ? (
            <p className="care-note">
              PostgreSQL, PgBouncer, Docker and cloudflared do not say which of their updates are for security, so those are
              not marked. Install them soon as well.
            </p>
          ) : null}
          {cut ? <p className="care-note">The list shows the first {packages.length} of {package_count} updates.</p> : null}
        </>
      )}
      {state.failed === "not_supported" ? null : (
        <p className="care-note">
          {state.automatic ? "The system also installs security updates by itself." : "The system does not install security updates by itself."}
          {held_back.length > 0
            ? ` ${held_back.length === 1 ? "One package is held back and stays as it is" : `${held_back.length} packages are held back and stay as they are`}: ${someOf(held_back.map(displayText))}.`
            : ""}
        </p>
      )}
    </section>
  );
}

function installIntro(chosen: CarePackage[], down: ReturnType<typeof restartedBy>): string {
  const what = chosen.some((item) => item.from === "") ? "Exactly the versions on this page are installed, with what they need." : "Exactly the versions on this page are installed.";
  if (down.length === 0) {
    return `${what} No database goes down, and applications notice nothing.`;
  }
  return `${what} ${down.length === 1 ? downWith[down[0]] : `${namesOf(down)} are away for up to a minute. Open connections break, and applications have to connect again.`}`;
}

/** Each package with the version it has and the one it gets. What differs stands out. */
function Packages({ packages, label, waiting = false }: { packages: CarePackage[]; label: string; waiting?: boolean }) {
  const [all, setAll] = useState(false);
  const headId = useId();
  const listRef = useRef<HTMLUListElement>(null);
  // One more row takes no more room than the button.
  const shown = all || packages.length <= shownPackages + 1 ? packages : packages.slice(0, shownPackages);
  return (
    <>
      <span id={headId} className="visually-hidden">
        {label}
      </span>
      <ul ref={listRef} className={waiting ? "care-packages care-packages-waiting" : "care-packages"} aria-labelledby={headId} tabIndex={-1}>
        {shown.map((item) => (
          <li key={item.name}>
            <span className="identifier">{displayText(item.name)}</span>
            <Version from={displayText(item.from)} to={displayText(item.to)} />
            <span className="care-tag">{item.security ? "Security" : ""}</span>
          </li>
        ))}
      </ul>
      {shown.length < packages.length ? (
        <button
          type="button"
          className="link-button care-more"
          onClick={() => {
            setAll(true);
            // The button is gone afterwards.
            listRef.current?.focus({ preventScroll: true });
          }}
        >
          Show {packages.length - shown.length} more
        </button>
      ) : null}
    </>
  );
}

function Version({ from, to }: { from: string; to: string }) {
  if (from === "") {
    return (
      <span className="care-version identifier">
        <span className="care-from">new</span> <b>{to}</b>
      </span>
    );
  }
  const same = sameStart(from, to);
  return (
    <span className="care-version identifier">
      <span className="care-from">{from}</span>
      <span className="visually-hidden"> to </span>
      <span className="care-arrow" aria-hidden="true">
        →
      </span>
      <span>
        {to.slice(0, same)}
        <b>{to.slice(same)}</b>
      </span>
    </span>
  );
}
