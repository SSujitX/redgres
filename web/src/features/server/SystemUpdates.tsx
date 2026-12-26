import { useId, useLayoutEffect, useRef, useState } from "react";
import type { CarePackage, CareScope, CareState } from "../../api/server";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import { chosenPackages, downWith, heldRedis, losesUsers, namesOf, redisNote, restartedBy, restartsSomething, sameStart, unmarkedNames } from "./careText";
import type { Ask } from "./UpdatesPage";
import { listOf, someOf } from "./words";

/** So many packages show before the rest is asked for. */
const shownPackages = 8;

/** Beside other services that are away for up to a minute. */
const redisLoads = "Redis takes longer when it holds many GB, because it loads its data. Its keys and users stay.";

type SystemUpdatesProps = {
  state: CareState;
  os: string;
  busy: boolean;
  onAsk: Ask;
  onSelectArticle: (id: string, place?: string) => void;
};

/** The updates of the system and of Redis. The list is what would be installed, with nothing beside it. */
export default function SystemUpdates({ state, os, busy, onAsk, onSelectArticle }: SystemUpdatesProps) {
  const { packages, package_count, held_back } = state;
  const note = redisNote(state, busy);
  const security = packages.filter((item) => item.security).length;
  const [scope, setScope] = useState<CareScope>("all");
  const [databases, setDatabases] = useState(false);
  const inScope = chosenPackages(packages, scope, true);
  const ordinary = inScope.filter((item) => !restartsSomething(item));
  const restarting = inScope.filter(restartsSomething);
  const chosen = chosenPackages(packages, scope, databases);
  const down = restartedBy(restarting);
  const downNow = databases ? down : [];
  // An update of Docker restarts Redis as well.
  const forgets = Boolean(state.redis_users_in_memory && downNow.includes("redis"));
  const redis = packages.some((item) => item.image);
  const heldPackages = held_back.filter((item) => item !== heldRedis);
  // Beyond what the list holds nobody can count here.
  const cut = package_count > packages.length;
  const canChoose = security > 0 && security < packages.length;
  const unmarked = unmarkedNames(packages);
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
                  intro: installIntro(chosen, downNow, scope === "security" ? unmarked : [], forgets),
                  agree: forgets ? losesUsers.agree : undefined,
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
          {canChoose ? (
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
          {unmarked.length > 0 ? (
            <p className="care-note">
              {listOf(unmarked)} {unmarked.length === 1 ? "does not say which of its" : "do not say which of their"} updates are for
              security{canChoose ? ", so “Security only” leaves those out" : ""}. Install them soon as well.
            </p>
          ) : null}
          {cut ? (
            <p className="care-note">
              The list shows the first {packages.length} of {package_count} updates.
            </p>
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
                  <small>{away(restarting, down)}</small>
                </span>
              </label>
              <Packages key={scope} packages={restarting} label={`Updates that restart ${namesOf(down)}`} waiting={!databases} />
            </div>
          ) : null}
        </>
      )}
      {state.failed === "not_supported" ? null : (
        <p className="care-note">
          {state.automatic
            ? `The system also installs security updates by itself${redis ? ", but not the one of Redis" : ""}.`
            : "The system does not install security updates by itself."}
          {heldPackages.length > 0
            ? ` ${heldPackages.length === 1 ? "One package is held back and stays as it is" : `${heldPackages.length} packages are held back and stay as they are`}: ${someOf(heldPackages.map(displayText))}.`
            : ""}
        </p>
      )}
      {note ? (
        <p className="care-note">
          {note}{" "}
          <button type="button" className="link-button" onClick={() => onSelectArticle("updates", headingPlace("If something does not work"))}>
            What to do
          </button>
        </p>
      ) : null}
    </section>
  );
}

/** What the box brings with it. A new image of Redis is quicker than packages, and people fear for their keys. */
function away(restarting: CarePackage[], down: ReturnType<typeof restartedBy>): string {
  if (restarting.every((item) => item.image)) {
    return `It is the patch that this Redgres was tested with. ${downWith.redis}`;
  }
  return `${down.length === 1 ? "It is" : "They are"} away for up to a minute while the packages are installed. Applications have to connect again.${
    restarting.some((item) => item.image) ? ` Redis gets the patch that this Redgres was tested with. ${redisLoads}` : ""
  }`;
}

/** `leftOut` are those whose updates wait too, and who do not say whether they are for security. */
function installIntro(chosen: CarePackage[], down: ReturnType<typeof restartedBy>, leftOut: string[], forgets: boolean): string {
  const what = chosen.some((item) => item.from === "") ? "Exactly the versions on this page are installed, with what they need." : "Exactly the versions on this page are installed.";
  const without = leftOut.length === 0 ? "" : ` ${listOf(leftOut)} ${leftOut.length === 1 ? "is" : "are"} not part of it.`;
  if (down.length === 0) {
    return `${what}${without} No database goes down, and applications notice nothing.`;
  }
  if (down.length === 1 && !forgets) {
    return `${what} ${downWith[down[0]]}`;
  }
  const after = forgets ? ` ${losesUsers.warning}` : chosen.some((item) => item.image) ? ` ${redisLoads}` : "";
  return `${what} ${namesOf(down)} ${down.length === 1 ? "is" : "are"} away for up to a minute. Open connections break, and applications have to connect again.${after}`;
}

/** Each package with the version it has and the one it gets. What differs stands out. */
function Packages({ packages, label, waiting = false }: { packages: CarePackage[]; label: string; waiting?: boolean }) {
  const [all, setAll] = useState(false);
  const headId = useId();
  const listRef = useRef<HTMLUListElement>(null);
  const folded = useRef(false);
  // One more row takes no more room than the button.
  const long = packages.length > shownPackages + 1;
  const shown = all || !long ? packages : packages.slice(0, shownPackages);

  // Folded from far below, the list would be gone from view, and its button with it.
  useLayoutEffect(() => {
    const list = listRef.current;
    if (folded.current && list && list.getBoundingClientRect().top < 0) {
      list.scrollIntoView?.({ block: "start" });
    }
    folded.current = false;
  }, [all]);

  return (
    <div className="care-list">
      <span id={headId} className="visually-hidden">
        {label}
      </span>
      <ul ref={listRef} className={waiting ? "care-packages care-packages-waiting" : "care-packages"} aria-labelledby={headId}>
        {shown.map((item) => (
          <li key={item.name}>
            <span className="identifier">{displayText(item.name)}</span>
            <Version from={displayText(item.from)} to={displayText(item.to)} />
            <span className="care-tag">{item.security ? "Security" : ""}</span>
          </li>
        ))}
      </ul>
      {long ? (
        <p className={all ? "care-more care-more-open" : "care-more"}>
          <button
            type="button"
            className="link-button"
            aria-expanded={all}
            onClick={() => {
              folded.current = all;
              setAll(!all);
            }}
          >
            {all ? "Show fewer" : `Show ${packages.length - shown.length} more`}
          </button>
        </p>
      ) : null}
    </div>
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
