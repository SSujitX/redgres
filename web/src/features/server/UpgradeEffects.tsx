import { useEffect, useState } from "react";
import { fetchBackupStatus, type BackupStatus } from "../../api/backup";
import { WhenStamp } from "../../components/AuditText";
import type { SectionId } from "../../nav";
import { countOf } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import { duration, sinceThen } from "./words";

/** The timer runs daily, so a healthy server never gets this old. The same as on Health and backups. */
const staleAfterMs = 36 * 60 * 60 * 1000;

type UpgradeEffectsProps = {
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** What an upgrade does to this server. Every line is what the installer does, no more. */
export default function UpgradeEffects({ onNavigate, onSelectArticle }: UpgradeEffectsProps) {
  return (
    <div className="release-effects">
      <h3>What the upgrade touches</h3>
      <dl>
        <div>
          <dt>Keeps running</dt>
          <dd>PostgreSQL, PgBouncer and Redis. Applications stay connected.</dd>
        </div>
        <div>
          <dt>Stays as it is</dt>
          <dd>Databases, Redis keys, passwords and your settings.</dd>
        </div>
        <div>
          <dt>Replaced</dt>
          <dd>The program of Redgres. This console is away for about a minute. The tunnel and the tools can restart too.</dd>
        </div>
        <div>
          <dt>If the new version does not start</dt>
          <dd>
            The one from before comes back by itself. You can also{" "}
            <button
              type="button"
              className="link-button"
              onClick={() => onSelectArticle("updates", headingPlace("Go back to an earlier version"))}
            >
              go back by hand
            </button>
            .
          </dd>
        </div>
        <LastBackup onNavigate={onNavigate} />
      </dl>
    </div>
  );
}

/** An upgrade needs none, but this is the moment to know. It stands out only when there is none or it is old. */
function LastBackup({ onNavigate }: { onNavigate: (id: SectionId) => void }) {
  const [status, setStatus] = useState<BackupStatus | "unknown" | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    fetchBackupStatus({ signal: controller.signal })
      .then(({ status: code, body }) => {
        if (!controller.signal.aborted) {
          setStatus(code === 200 && typeof body.configured === "boolean" ? body : "unknown");
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setStatus("unknown");
        }
      });
    return () => controller.abort();
  }, []);

  const backup = status && status !== "unknown" && status.configured ? status.last_backup : undefined;
  const at = Date.parse(backup?.completed_at ?? "") > 0 ? (backup?.completed_at ?? "") : "";
  const without = backup?.failed_databases?.length ?? 0;
  const old = at !== "" && Date.now() - Date.parse(at) > staleAfterMs;
  const known = status !== null && status !== "unknown";
  return (
    <div className="release-backup">
      <dt>Last good backup</dt>
      <dd>
        {status === null ? (
          <span className="loading-line" />
        ) : (
          <span className={known && (at === "" || old || without > 0) ? "care-needed" : undefined}>
            {!known ? (
              "Not known, the result could not be read."
            ) : at === "" ? (
              status.configured ? "There is none yet." : "There is none. Backups are not set up."
            ) : (
              <>
                <WhenStamp brief value={at} />
                {without > 0 ? `, without ${countOf(without, "database")}` : ""}
                {old ? `. That is ${duration(Date.now() - Date.parse(at))} old.` : without > 0 ? "" : `, ${sinceThen(at)}`}
              </>
            )}
          </span>
        )}
        <button type="button" className="link-button" onClick={() => onNavigate("system")}>
          Health and backups
        </button>
      </dd>
    </div>
  );
}
