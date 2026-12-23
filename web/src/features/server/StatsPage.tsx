import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import type { Stats } from "../../api/server";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import Processes from "./Processes";
import type { Measure } from "./series";
import { StatsReader } from "./StatsReader";
import Timeline from "./Timeline";
import { Disks, ServiceUse, ThisServer } from "./Usage";
import { clock, duration, problemsOf, type Problem } from "./words";

type StatsPageProps = {
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** How this server is doing: the last hour, what uses it now, and what is running out. */
export default function StatsPage({ onNavigate, onSelectArticle }: StatsPageProps) {
  const [reader] = useState(() => new StatsReader());
  const { stats, points, everyMs, complete, live } = useSyncExternalStore(reader.subscribe, reader.snapshot);

  useEffect(() => {
    reader.start();
    document.addEventListener("visibilitychange", reader.onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", reader.onVisibility);
      reader.stop();
    };
  }, [reader]);

  const problems = stats ? problemsOf(stats, points) : [];
  const strained = new Set<Measure>(problems.flatMap(({ id }) => (id === "cpu" || id === "memory" ? [id] : [])));
  const lost = live === "retrying";
  const nothing = stats !== null && !stats.cpu && !stats.memory && !stats.network && !stats.disk_activity;
  // One sentence says it. A page of empty sections would only repeat it.
  const blind = nothing && !stats.system && stats.disks.length + stats.services.length + stats.processes.length === 0;

  return (
    <article className="stats-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Live stats</h1>
            <p>{lost ? lostText(stats) : stats ? summary(stats, problems, nothing) : "Is the server fine, and what uses it?"}</p>
            <p className="visually-hidden" role="status">
              {lost ? "The server does not answer. This page keeps asking." : stats ? "" : "Loading the stats of this server."}
            </p>
          </div>
          {blind ? null : <LiveButton live={live} disabled={stats === null} onFollow={(following) => reader.follow(following)} />}
        </div>
        {problems.length > 0 ? (
          <div className="stats-problems" role="status">
            {problems.map((problem) => (
              <p key={problem.id} className="form-warning">
                {problem.text} <Way problem={problem} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
              </p>
            ))}
          </div>
        ) : null}
      </header>
      {nothing ? null : (
        <Timeline stats={stats} points={points} everyMs={everyMs} complete={complete} strained={strained} stale={lost} />
      )}
      {blind ? null : (
        <>
          <div className="stats-columns" data-stale={lost || undefined}>
            <ServiceUse stats={stats} />
            <div className="stats-aside">
              <Disks stats={stats} onCleanUp={() => onNavigate("updates")} />
              <ThisServer stats={stats} />
            </div>
          </div>
          <div data-stale={lost || undefined}>
            <Processes stats={stats} />
          </div>
        </>
      )}
    </article>
  );
}

const liveWords = { on: "Live", off: "Paused", retrying: "Trying again" };

function LiveButton({ live, disabled, onFollow }: { live: keyof typeof liveWords; disabled: boolean; onFollow: (on: boolean) => void }) {
  const action = live === "off" ? "Go on showing new numbers" : "Stop showing new numbers";
  return (
    <button
      type="button"
      className={`text-button log-live log-live-${live}`}
      aria-label={`${liveWords[live]}. ${action}`}
      title={action}
      disabled={disabled}
      onClick={() => onFollow(live === "off")}
    >
      {liveWords[live]}
    </button>
  );
}

function lostText(stats: Stats | null): ReactNode {
  return stats
    ? `No answer from the server since ${clock(Date.parse(stats.at))} UTC. This page keeps asking.`
    : "The stats of this server are unavailable. This page keeps asking.";
}

function summary({ at, system }: Stats, problems: Problem[], nothing: boolean): string {
  const name = system?.hostname ? displayText(system.hostname) : "This server";
  const runs = system?.started_at ? Date.parse(at) - Date.parse(system.started_at) : NaN;
  const first = Number.isNaN(runs) ? "" : `${name} has been running for ${duration(runs)}.`;
  if (nothing) {
    return `${first} ${first ? "It" : "This server"} does not let Redgres measure how busy it is. This happens in some containers.`.trim();
  }
  return `${first}${problems.length === 0 ? " Nothing is running out." : ""}`.trim();
}

function Way({ problem, onNavigate, onSelectArticle }: StatsPageProps & { problem: Problem }) {
  const ways: Record<Problem["way"], [string, () => void]> = {
    clean: ["Make room", () => onNavigate("updates")],
    restart: ["Restart it", () => onNavigate("updates")],
    memory: ["What to do", () => onSelectArticle("server-health", headingPlace("Memory"))],
    processor: ["What to do", () => onSelectArticle("server-health", headingPlace("Processor"))],
  };
  const [words, go] = ways[problem.way];
  return (
    <button type="button" className="link-button" onClick={go}>
      {words}
    </button>
  );
}

