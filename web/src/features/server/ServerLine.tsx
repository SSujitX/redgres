import { useEffect, useState } from "react";
import { fetchCare, fetchStats, type CareState, type Stats } from "../../api/server";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import { fromStats } from "./series";
import { freeShare, lowDisk, share, size } from "./words";

type ServerLineProps = {
  /** Asks again when it changes. */
  asked: number;
  onNavigate: (id: SectionId) => void;
};

/**
 * The server in one line for Overview. Its place is there from the start. What cannot be
 * read is left out, because the page behind the link says why.
 */
export default function ServerLine({ asked, onNavigate }: ServerLineProps) {
  const [stats, setStats] = useState<Stats | null>(null);
  const [state, setState] = useState<CareState | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    function show<T>(answer: Promise<T>, take: (value: T) => void) {
      answer.then((value) => signal.aborted || take(value)).catch(() => {});
    }
    show(fetchStats(false, signal), setStats);
    show(fetchCare(false, signal), ({ care }) => setState(care?.state ?? null));
    return () => controller.abort();
  }, [asked]);

  const now = stats && fromStats(stats);
  const fullest = [...(stats?.disks ?? [])].sort((a, b) => freeShare(a) - freeShare(b)).at(0);
  const low = fullest !== undefined && freeShare(fullest) < lowDisk;
  const facts = [
    { name: "Processor", value: now?.cpu == null ? "" : share(now.cpu), low: false },
    { name: "Memory", value: now?.memory == null ? "" : share(now.memory), low: false },
    { name: "Disk", value: fullest ? `${size(fullest.free_bytes)} free` : "", low },
  ].filter(({ value }) => value !== "");
  const security = state?.security_count ?? 0;
  const updates = security > 0 ? `${countOf(security, "security update")}` : state?.package_count ? countOf(state.package_count, "update") : "";

  return (
    <section className="server-line" aria-labelledby="overview-server-title">
      <h2 id="overview-server-title">This server</h2>
      {facts.length > 0 ? (
        <dl>
          {facts.map((fact) => (
            <div key={fact.name}>
              <dt>{fact.name}</dt>
              <dd className={fact.low ? "server-line-low" : undefined}>{fact.value}</dd>
            </div>
          ))}
        </dl>
      ) : null}
      <div className="server-line-ways">
        {state?.release.newer && state.release.latest ? (
          <button type="button" className="link-button" onClick={() => onNavigate("updates")}>
            Redgres {displayText(state.release.latest)} is out
          </button>
        ) : null}
        {updates ? (
          <button type="button" className="link-button" onClick={() => onNavigate("updates")}>
            {updates}
          </button>
        ) : null}
        <button type="button" className="link-button" onClick={() => onNavigate("stats")}>
          Live stats
        </button>
      </div>
    </section>
  );
}
