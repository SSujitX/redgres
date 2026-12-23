import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import type { Stats } from "../../api/server";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import { isBusy } from "./careText";
import FreeUp, { freeable } from "./FreeUp";
import Processes from "./Processes";
import RunPanel from "./RunPanel";
import type { Measure } from "./series";
import { StatsReader } from "./StatsReader";
import Timeline from "./Timeline";
import { Disks, ServiceUse, ThisServer } from "./Usage";
import { useCare } from "./useCare";
import { clock, duration, problemsOf, type Problem } from "./words";

type StatsPageProps = {
  csrf: string;
  /** A service stopped or came back, or the server fell silent. */
  onServicesChanged?: () => void;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

/** How this server is doing: the last hour, what uses it now, and what is running out. */
export default function StatsPage({ csrf, onServicesChanged, onNavigate, onSelectArticle }: StatsPageProps) {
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

  const { care, silentSince, news, look, accept } = useCare(() => {});
  const [freeing, setFreeing] = useState(false);
  const opener = useRef<HTMLElement | null>(null);
  const run = care?.run ?? null;
  const busy = isBusy(run);
  const canFree = freeable(care?.state ?? null).length > 0;

  function freeUp(from: HTMLElement) {
    if (busy) {
      return;
    }
    // The other page says why there is nothing to choose from: no helper, no look yet, or nothing left.
    if (!canFree) {
      onNavigate("updates");
      return;
    }
    opener.current = from;
    setFreeing(true);
    look(); // for the sizes of now
  }

  const problems = stats ? problemsOf(stats, points) : [];
  const strained = new Set<Measure>(problems.flatMap(({ id }) => (id === "cpu" || id === "memory" ? [id] : [])));
  const lost = live === "retrying";
  const running = lost ? "nobody knows" : (stats?.services.map((service) => `${service.id} ${service.running}`).join() ?? "");
  useEffect(() => {
    if (running !== "") {
      onServicesChanged?.();
    }
  }, [running, onServicesChanged]);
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
          <div className="page-actions">
            <button
              type="button"
              className="text-button"
              disabled={care === null}
              aria-disabled={busy || undefined}
              onClick={(event) => freeUp(event.currentTarget)}
            >
              Free up
            </button>
            {blind ? null : <LiveButton live={live} disabled={stats === null} onFollow={(following) => reader.follow(following)} />}
          </div>
        </div>
        {problems.length > 0 ? (
          <div className="stats-problems" role="status">
            {problems.map((problem) => (
              <p key={problem.id} className="form-warning">
                {problem.text} <Way problem={problem} onFreeUp={freeUp} onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
              </p>
            ))}
          </div>
        ) : null}
      </header>
      {run && (busy ? run.action !== "check" : news && run.action === "clean") ? (
        <RunPanel
          key={run.id}
          run={run}
          silentSince={silentSince}
          news
          rebootNeeded={care?.state?.reboot_needed ?? false}
          onNavigate={onNavigate}
          onCleanUp={() => onNavigate("updates")}
        />
      ) : null}
      {nothing ? null : (
        <Timeline stats={stats} points={points} everyMs={everyMs} complete={complete} strained={strained} stale={lost} />
      )}
      {blind ? null : (
        <>
          <div className="stats-columns" data-stale={lost || undefined}>
            <ServiceUse stats={stats} />
            <div className="stats-aside">
              <Disks stats={stats} />
              <ThisServer stats={stats} />
            </div>
          </div>
          <div data-stale={lost || undefined}>
            <Processes stats={stats} />
          </div>
        </>
      )}
      {freeing && care?.state ? (
        <FreeUp
          csrf={csrf}
          state={care.state}
          returnFocusRef={opener}
          onStarted={(id, request) => {
            setFreeing(false);
            accept(id, request);
            window.scrollTo({ top: 0 });
          }}
          onOutdated={look}
          onCancel={() => setFreeing(false)}
        />
      ) : null}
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

type WayProps = Pick<StatsPageProps, "onNavigate" | "onSelectArticle"> & { problem: Problem; onFreeUp: (from: HTMLElement) => void };

function Way({ problem, onFreeUp, onNavigate, onSelectArticle }: WayProps) {
  const ways: Record<Problem["way"], [string, (from: HTMLElement) => void]> = {
    clean: ["Make room", onFreeUp],
    restart: ["Restart it", () => onNavigate("updates")],
    memory: ["What to do", () => onSelectArticle("server-health", headingPlace("Memory"))],
    processor: ["What to do", () => onSelectArticle("server-health", headingPlace("Processor"))],
  };
  const [words, go] = ways[problem.way];
  return (
    <button type="button" className="link-button" onClick={(event) => go(event.currentTarget)}>
      {words}
    </button>
  );
}

