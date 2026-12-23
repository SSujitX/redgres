import type { CareState } from "../../api/server";
import { displayText } from "../../text/displayText";
import type { Ask } from "./UpdatesPage";

const releases = "https://github.com/SSujitX/redgres/releases";

function News({ children }: { children: string }) {
  return (
    <a href={releases} target="_blank" rel="noreferrer">
      {children}
    </a>
  );
}

/** Redgres itself: what is installed, and whether there is a newer one. */
export default function RedgresRelease({ release, busy, onAsk }: { release: CareState["release"]; busy: boolean; onAsk: Ask }) {
  const installed = displayText(release.installed);
  const latest = displayText(release.latest ?? "");
  return (
    <section className="care-section" aria-labelledby="care-redgres">
      <div className="care-head">
        <h2 id="care-redgres">Redgres</h2>
        {release.newer && latest ? (
          <button
            type="button"
            className="text-button"
            disabled={busy}
            onClick={(event) =>
              onAsk(
                {
                  title: `Upgrade Redgres to ${latest}?`,
                  intro:
                    "This console is away for about a minute. PostgreSQL and Redis go on. If the new version does not start, the one from before comes back by itself.",
                  confirm: "Upgrade Redgres",
                  request: { action: "upgrade", version: release.latest ?? "" },
                },
                event.currentTarget,
              )
            }
          >
            Upgrade to {latest}
          </button>
        ) : null}
      </div>
      <p className="care-state">
        {release.newer && latest ? (
          <>
            {latest} is out, {installed} is installed. <News>What is new</News>
          </>
        ) : latest ? (
          <>{installed} is installed, the newest version.</>
        ) : (
          <>
            {installed ? `${installed} is installed. ` : ""}The newest version is unknown, because GitHub did not answer.
          </>
        )}
      </p>
    </section>
  );
}
