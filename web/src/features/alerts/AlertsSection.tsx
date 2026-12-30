import { useRef, useState, type RefObject } from "react";
import { testLife, testWay, type AlertsAnswer, type AlertWay, type Delivery } from "../../api/alerts";
import { errorMessage } from "../../api/client";
import LoadProblem from "../../components/LoadProblem";
import type { SectionId } from "../../nav";
import { headingPlace } from "../docs/places";
import { duration } from "../server/words";
import SettingRow from "../settings/SettingRow";
import { failureText, kinds, wayName } from "./alertText";
import { LifeDialog, LifeOffDialog, NameDialog, RemoveWayDialog, SignInsDialog } from "./SmallDialogs";
import type { useAlerts } from "./useAlerts";
import WayDialog from "./WayDialog";

type AlertsSectionProps = {
  csrf: string;
  answer: ReturnType<typeof useAlerts>;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

type Opened = { what: "add" | "life" | "life-off" | "name" | "sign-ins" } | { what: "change" | "remove"; way: AlertWay };

/** The watch service has no id of its own. */
const life = "life";

/** "3 hours ago" is wrong as soon as it stands there for long, so it is only as fine as a minute. */
function ago(at: string): string {
  const past = Date.now() - Date.parse(at);
  return past < 60_000 ? "just now" : `${duration(past)} ago`;
}

/** Who is told when something goes wrong, and in which way. Every change takes the password, a test does not. */
export default function AlertsSection({ csrf, answer, onNavigate, onSelectArticle }: AlertsSectionProps) {
  const { alerts, error, keep, readAgain } = answer;
  const [opened, setOpened] = useState<Opened | null>(null);
  const [testing, setTesting] = useState("");
  /** What was tried since the page was opened, and what the server said when it did not try. */
  const [tried, setTried] = useState<Record<string, string>>({});
  const openerRef = useRef<HTMLElement | null>(null);
  const listRef = useRef<HTMLUListElement>(null);

  if (alerts === null) {
    return error ? (
      <LoadProblem text={error} onRetry={readAgain} />
    ) : (
      <>
        <p className="visually-hidden" role="status">
          Loading the alerts.
        </p>
        <ul className="setting-rows" aria-hidden="true">
          {["Messages", "Watch service", "Sign-ins from a new address", "Name of this server"].map((name) => (
            <li key={name}>
              <SettingRow id={`loading-${name}`} name={name} about={<span className="loading-line" />} wide>
                <span className="loading-line" />
              </SettingRow>
            </li>
          ))}
        </ul>
      </>
    );
  }

  function open(next: Opened, opener: HTMLElement) {
    openerRef.current = opener;
    setOpened(next);
  }

  async function test(id: string) {
    if (testing) {
      return;
    }
    setTesting(id);
    let said = "";
    try {
      const result = await (id === life ? testLife(csrf) : testWay(id, csrf));
      if (result.status !== 200 || !keep(result.body)) {
        said = errorMessage(result.body, "The test did not start.");
      }
    } catch {
      said = "The test did not start.";
    }
    setTried((now) => ({ ...now, [id]: said }));
    setTesting("");
  }

  /** After a change of where a message goes, a message says at once whether it gets there. */
  function saved(body: AlertsAnswer, id = "") {
    setOpened(null);
    keep(body);
    if (id) {
      void test(id);
    }
  }

  const dialog = {
    csrf,
    returnFocusRef: openerRef as RefObject<HTMLElement | null>,
    onOutdated: readAgain,
    onCancel: () => setOpened(null),
  };
  const full = alerts.ways.length >= alerts.most_ways;

  /** The line below a way: what happened last. */
  function last(id: string, { last_at, failed }: Delivery, words: { never: string; done: string; last: string }): string {
    if (testing === id) {
      return "Trying it now.";
    }
    if (failed) {
      return last_at ? `The last one that arrived was ${ago(last_at)}.` : "";
    }
    return tried[id] === "" ? words.done : last_at ? `${words.last} ${ago(last_at)}.` : words.never;
  }

  const problem = (id: string, { failed }: Delivery, way?: AlertWay) =>
    testing === id ? "" : tried[id] || (failed ? failureText(failed, way?.kind ?? "life", way) : "");

  function testButton(id: string) {
    return (
      <button type="button" className="text-button" aria-disabled={testing !== "" || undefined} onClick={() => void test(id)}>
        Test
      </button>
    );
  }

  return (
    <>
      {alerts.unreadable ? (
        <p className="form-warning alerts-lost" role="alert">
          The file with these settings is damaged, so nobody is told anything. Set them up again.
        </p>
      ) : null}
      <ul ref={listRef} className="setting-rows" tabIndex={-1}>
        <li>
          <SettingRow
            id="setting-messages"
            name="Messages"
            about={
              <>
                When something goes wrong on this server, Redgres writes to you: once when it starts, once a day while it lasts, and once when it is over.
                {full ? ` There can be ${alerts.most_ways} ways at once. ` : " "}
                <button type="button" className="doc-link" onClick={() => onSelectArticle("alerts")}>
                  What it checks
                </button>
              </>
            }
            wide
          >
            <button
              type="button"
              className={alerts.ways.length === 0 ? "primary-button" : "text-button"}
              aria-describedby="setting-messages-about"
              aria-disabled={full || undefined}
              onClick={(event) => full || open({ what: "add" }, event.currentTarget)}
            >
              Add a way
            </button>
          </SettingRow>
        </li>
        {alerts.ways.map((way) => {
          const id = `setting-way-${way.id}`;
          const name = wayName(way);
          return (
            <li key={way.id}>
              <SettingRow
                id={id}
                name={name}
                about={
                  <>
                    {way.kind === "email" || !way.address ? null : (
                      <>
                        <span className="bidi-isolate">{way.address}</span>.{" "}
                      </>
                    )}
                    {last(way.id, way, {
                      never: "Nothing was sent yet.",
                      done: "The test is sent. Look whether it has arrived.",
                      last: "Last message",
                    })}
                  </>
                }
                problem={problem(way.id, way, way)}
                wide
              >
                <div className="setting-actions" role="group" aria-labelledby={`${id}-name`}>
                  {testButton(way.id)}
                  {Object.hasOwn(kinds, way.kind) ? (
                    <button type="button" className="text-button" onClick={(event) => open({ what: "change", way }, event.currentTarget)}>
                      Change
                    </button>
                  ) : null}
                  <button type="button" className="text-button" onClick={(event) => open({ what: "remove", way }, event.currentTarget)}>
                    Remove
                  </button>
                </div>
              </SettingRow>
            </li>
          );
        })}
        <li>
          <SettingRow
            id="setting-life"
            name="Watch service"
            about={
              alerts.life ? (
                <>
                  <span className="bidi-isolate">{alerts.life.address}</span>.{" "}
                  {last(life, alerts.life, {
                    never: "It was not called yet.",
                    done: "It was called just now.",
                    last: "Last called",
                  })}
                </>
              ) : (
                <>
                  A server that is down cannot write to you. A service outside can: Redgres calls it every five minutes, and it writes to you when no call
                  comes.{" "}
                  <button type="button" className="doc-link" onClick={() => onSelectArticle("alerts", headingPlace("When the whole server is down"))}>
                    Which one to take
                  </button>
                </>
              )
            }
            problem={alerts.life ? problem(life, alerts.life) : ""}
            wide
          >
            {alerts.life ? (
              <div className="setting-actions" role="group" aria-labelledby="setting-life-name">
                {testButton(life)}
                <button type="button" className="text-button" onClick={(event) => open({ what: "life" }, event.currentTarget)}>
                  Change
                </button>
                <button type="button" className="text-button" onClick={(event) => open({ what: "life-off" }, event.currentTarget)}>
                  Turn off
                </button>
              </div>
            ) : (
              <button
                type="button"
                className="text-button"
                aria-describedby="setting-life-about"
                onClick={(event) => open({ what: "life" }, event.currentTarget)}
              >
                Set up
              </button>
            )}
          </SettingRow>
        </li>
        <li>
          <SettingRow
            id="setting-sign-ins"
            name="Sign-ins from a new address"
            about="A message when the console is opened from an address that is not in the audit log of the last 90 days."
          >
            <button
              type="button"
              role="switch"
              className="switch"
              aria-checked={alerts.sign_ins}
              aria-labelledby="setting-sign-ins-name"
              aria-describedby="setting-sign-ins-about"
              onClick={(event) => open({ what: "sign-ins" }, event.currentTarget)}
            >
              <span />
            </button>
          </SettingRow>
        </li>
        <li>
          <SettingRow
            id="setting-server-name"
            name="Name of this server"
            about={
              <>
                <b className="bidi-isolate">{alerts.server_name}</b> stands in every message, so that you know which server it is about.
              </>
            }
            wide
          >
            <button
              type="button"
              className="text-button"
              aria-describedby="setting-server-name-name"
              onClick={(event) => open({ what: "name" }, event.currentTarget)}
            >
              Change
            </button>
          </SettingRow>
        </li>
      </ul>
      <p className="settings-note muted-copy">
        These settings stay on this server. They are in no backup and not in the file for a new server, so there you set them up again.
      </p>
      <p className="visually-hidden" role="status">
        {testing ? "Trying it now." : ""}
      </p>
      {opened?.what === "add" ? <WayDialog {...dialog} onNavigate={onNavigate} onSaved={(body) => saved(body, body.added)} /> : null}
      {opened?.what === "change" ? <WayDialog {...dialog} onNavigate={onNavigate} way={opened.way} onSaved={(body) => saved(body, opened.way.id)} /> : null}
      {opened?.what === "remove" ? (
        <RemoveWayDialog {...dialog} returnFocusRef={listRef} way={opened.way} last={alerts.ways.length === 1} onDone={(body) => saved(body)} />
      ) : null}
      {opened?.what === "life" ? <LifeDialog {...dialog} onNavigate={onNavigate} life={alerts.life} onDone={(body) => saved(body, life)} /> : null}
      {opened?.what === "life-off" ? <LifeOffDialog {...dialog} returnFocusRef={listRef} onDone={(body) => saved(body)} /> : null}
      {opened?.what === "name" ? <NameDialog {...dialog} alerts={alerts} onDone={(body) => saved(body)} /> : null}
      {opened?.what === "sign-ins" ? <SignInsDialog {...dialog} alerts={alerts} onDone={(body) => saved(body)} /> : null}
    </>
  );
}
