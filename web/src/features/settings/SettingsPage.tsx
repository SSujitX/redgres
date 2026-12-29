import { useEffect, useRef, type ReactNode } from "react";
import { loadMessage } from "../../api/client";
import LoadProblem from "../../components/LoadProblem";
import { useShownPart } from "../../components/useShownPart";
import type { SectionId, SettingsPart } from "../../nav";
import AlertsSection from "../alerts/AlertsSection";
import { useAlerts } from "../alerts/useAlerts";
import { useChangeSwitches } from "../data/useChangeSwitches";
import AccessSection from "../postgres/AccessSection";
import { useServerAccess } from "../postgres/useServerAccess";
import { useStorage } from "../system/useStorage";
import Missing from "./Missing";
import RecordLimits from "./RecordLimits";
import SettingRow from "./SettingRow";
import SwitchRows from "./SwitchRows";
import TwoStepRow from "./TwoStepRow";
import { useTwoStep } from "./useTwoStep";

type SettingsPageProps = {
  csrf: string;
  /** The part to show first, when another page led here. */
  part?: SettingsPart | null;
  focusNonce?: number;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onChangePassword: () => void;
};

/** Everything the owner can change about this server, in the order of the menu. */
export default function SettingsPage({
  csrf,
  part = null,
  focusNonce = 0,
  onNavigate,
  onSelectArticle,
  onChangePassword,
}: SettingsPageProps) {
  const changes = useChangeSwitches(csrf);
  // A late answer about access makes its row higher. Once the switches below can be used, it waits for the owner.
  const access = useServerAccess(changes.switches === null);
  const accessIsStill = access.state ? !access.state.applying : access.silent;
  const storage = useStorage();
  const twoStep = useTwoStep();
  const alerts = useAlerts();
  const pageRef = useRef<HTMLElement | null>(null);
  const arrived = [access.state, changes.switches, storage.storage, twoStep.state, alerts.alerts].filter((answer) => answer !== null).length;
  useShownPart(pageRef, part && partId(part), focusNonce, arrived);
  // The message at the top would push away what can be used, so it stands there only when the switches are missing
  // too. Then it speaks for every part. Otherwise a part speaks for itself, at its place.
  const missing = {
    records: changes.failure !== null && storage.storage === null && storage.error !== "",
    access: changes.failure !== null && access.state === null && (access.silent || storage.error !== ""),
    twoStep: changes.failure !== null && twoStep.state === null && twoStep.error !== "",
    alerts: changes.failure !== null && alerts.alerts === null && alerts.error !== "",
  };

  function loadMissing() {
    changes.retry();
    if (missing.records) {
      storage.readAgain();
    }
    if (missing.twoStep) {
      twoStep.readAgain();
    }
    if (missing.alerts) {
      alerts.readAgain();
    }
    if (access.state === null) {
      access.askAgain();
    }
  }

  // The one that goes on asking got its answer, so the others will get theirs.
  const reached = access.state !== null;
  useEffect(() => {
    if (reached && changes.failure) {
      loadMissing();
    }
  // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the first answer comes
  }, [reached]);

  return (
    <article ref={pageRef} className="settings-page">
      <header className="page-header">
        <h1 tabIndex={-1}>Settings</h1>
        <p>
          Who may connect, what this console may change, how much it keeps, and where it writes to you. Most changes take
          your password.
        </p>
      </header>
      {changes.dialog}
      {changes.failure ? (
        <LoadProblem
          text={loadMessage(changes.failure.result, `${missing.records && missing.access ? "the" : "some"} settings cannot be shown`)}
          onRetry={loadMissing}
        />
      ) : null}
      <Part id="postgres" title="PostgreSQL">
        <ul className="setting-rows">
          <li>
            {missing.access ? (
              <Missing>Who may connect is not loaded.</Missing>
            ) : (
              <AccessSection csrf={csrf} access={access} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
            )}
          </li>
          <SwitchRows
            kinds={["postgres_row_edit", "postgres_row_delete", "postgres_truncate", "postgres_drop"]}
            changes={changes}
            still={accessIsStill}
          />
        </ul>
      </Part>
      <Part id="redis" title="Redis">
        <ul className="setting-rows">
          <SwitchRows kinds={["redis_key_edit", "redis_key_delete"]} changes={changes} still={accessIsStill} />
        </ul>
      </Part>
      <Part id="records" title="Logs and records">
        {missing.records ? (
          <ul className="setting-rows">
            <li>
              <Missing>How much is kept is not loaded.</Missing>
            </li>
          </ul>
        ) : (
          <RecordLimits csrf={csrf} answer={storage} />
        )}
      </Part>
      <Part id="alerts" title="Alerts">
        {missing.alerts ? (
          <ul className="setting-rows">
            <li>
              <Missing>Who is told when something goes wrong is not loaded.</Missing>
            </li>
          </ul>
        ) : (
          <AlertsSection csrf={csrf} answer={alerts} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
        )}
      </Part>
      <Part id="account" title="Your sign-in">
        <ul className="setting-rows">
          <li>
            <SettingRow
              id="setting-password"
              name="Password"
              about="Opens this console and, if it is turned on, the terminal. After a change you sign in again, and all API keys stop working."
              wide
            >
              <button
                type="button"
                className="text-button"
                aria-describedby="setting-password-about"
                onClick={onChangePassword}
              >
                Change password
              </button>
            </SettingRow>
          </li>
          <li>
            {missing.twoStep ? (
              <Missing>Whether the second step is on is not loaded.</Missing>
            ) : (
              <TwoStepRow csrf={csrf} answer={twoStep} onSelectArticle={onSelectArticle} />
            )}
          </li>
        </ul>
      </Part>
    </article>
  );
}

function partId(part: SettingsPart): string {
  return `settings-${part}`;
}

function Part({ id, title, children }: { id: SettingsPart; title: string; children: ReactNode }) {
  return (
    <section className="settings-part" aria-labelledby={partId(id)}>
      <h2 id={partId(id)} tabIndex={-1}>
        {title}
      </h2>
      <div>{children}</div>
    </section>
  );
}
