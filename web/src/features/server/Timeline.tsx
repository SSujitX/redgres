import { useId, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import type { Stats } from "../../api/server";
import { covers, draw, fromStats, highest, nearest, roof, stretches, windowMs, type Measure, type Point } from "./series";
import { clock, duration, notMeasured, rate, roundRate, share, sizeOf } from "./words";

/** `up` grows from the base, `down` hangs below it, so that two lines are told apart by their place. */
type Track = { name: string; up: Measure; down?: Measure; words: [string, string?] };

const tracks: Track[] = [
  { name: "Processor", up: "cpu", words: ["busy"] },
  { name: "Memory", up: "memory", words: ["used"] },
  { name: "Network", up: "received", down: "sent", words: ["received", "sent"] },
  { name: "Disk activity", up: "read", down: "written", words: ["read", "written"] },
];

const ticks = ["1 hour ago", "45 min", "30 min", "15 min"];
const minute = 60_000;

type TimelineProps = {
  /** Null while the first answer is on its way. */
  stats: Stats | null;
  points: Point[];
  everyMs: number;
  /** Whether what came before this page was opened is part of the points. */
  complete: boolean;
  /** What is running out, by the name of the measure. */
  strained: ReadonlySet<Measure>;
  /** The numbers are from before the connection was lost. */
  stale: boolean;
};

/**
 * The last hour of the server in four charts with one time. Pointing at any of them, or
 * moving with the arrow keys, shows the same moment in all four, and the numbers beside
 * them are then those of that moment.
 */
export default function Timeline({ stats, points, everyMs, complete, strained, stale }: TimelineProps) {
  const hintId = useId();
  const ruler = useRef<HTMLDivElement>(null);
  const [chosen, setChosen] = useState<number | null>(null);
  /** A finger is gone after it chose, and the moment stays until it is sent away. */
  const [held, setHeld] = useState(false);
  const now = stats ? fromStats(stats) : null;
  const end = now?.t ?? 0;
  const from = end - windowMs;
  // The moment moves on with the charts, and is gone when they have left it behind.
  const at = chosen === null || chosen < from ? -1 : nearest(points, chosen);
  const moment = at >= 0 && at < points.length - 1 ? points[at] : null;
  const shown = moment ?? now;
  const place = (t: number) => `${((t - from) / windowMs) * 100}%`;
  const since = complete && points.length > 0 && points[0].t - from > 3 * minute ? points[0].t : null;

  function point(event: PointerEvent) {
    const box = ruler.current?.getBoundingClientRect();
    if (!box || points.length === 0) {
      return;
    }
    const x = (event.clientX - box.left) / box.width;
    setHeld(event.pointerType === "touch");
    setChosen(x < -0.01 || x > 1.01 ? null : from + x * windowMs);
  }

  function onKeyDown(event: KeyboardEvent) {
    const last = points.length - 1;
    const present = moment ? at : last;
    const next = {
      ArrowLeft: present - 1,
      ArrowDown: present - 1,
      ArrowRight: present + 1,
      ArrowUp: present + 1,
      PageDown: nearest(points, (points[present]?.t ?? 0) - 5 * minute),
      PageUp: nearest(points, (points[present]?.t ?? 0) + 5 * minute),
      Home: 0,
      End: last,
      Escape: last,
    }[event.key];
    if (next === undefined || last < 0) {
      return;
    }
    event.preventDefault();
    setChosen(next >= last ? null : points[Math.max(0, next)].t);
  }

  const words = moment ? spoken(moment) : "Now";
  return (
    <section
      className="timeline"
      aria-label="The last hour"
      aria-busy={stats === null}
      data-stale={stale || undefined}
      onPointerMove={(event) => {
        if (event.pointerType !== "touch" || event.buttons > 0) {
          point(event);
        }
      }}
      onPointerLeave={(event) => {
        if (event.pointerType !== "touch") {
          setChosen(null);
        }
      }}
      // The browser took the finger to scroll the page.
      onPointerCancel={() => setChosen(null)}
    >
      <div className="timeline-head">
        <div
          ref={ruler}
          className="timeline-ruler"
          role="slider"
          tabIndex={stats ? 0 : -1}
          aria-label="Moment"
          aria-describedby={hintId}
          aria-valuemin={-60}
          aria-valuemax={0}
          aria-valuenow={moment ? -Math.round((end - moment.t) / minute) : 0}
          aria-valuetext={words}
          onKeyDown={onKeyDown}
          onBlur={() => setChosen(null)}
          onPointerDown={point}
        >
          {ticks.map((tick, index) => (
            <span
              key={tick}
              className={moment && covers((moment.t - from) / windowMs, index, ruler.current?.clientWidth ?? 0) ? "timeline-under" : undefined}
              style={{ left: `${index * 25}%` }}
            >
              {tick}
            </span>
          ))}
          {moment ? (
            <b className="timeline-playhead" style={{ left: `clamp(32px, ${place(moment.t)}, 100% - 32px)` }}>
              {clock(moment.t)}
            </b>
          ) : null}
        </div>
        <p className="timeline-when">
          {moment ? `${duration(end - moment.t)} ago` : "Now"}
          {moment && held ? (
            <button type="button" className="link-button" onClick={() => setChosen(null)}>
              Back to now
            </button>
          ) : null}
        </p>
        <span id={hintId} className="visually-hidden">
          The left and right arrow keys move through the last hour, Escape goes back to now.
        </span>
      </div>
      {tracks.map((track) => {
        const { name, up, down } = track;
        const most = down ? roof(highest(points, up, down)) : 100;
        const base = down ? 50 : 100;
        const sides: [Measure, number][] = down
          ? [
              [up, -50],
              [down, 50],
            ]
          : [[up, -100]];
        return (
          <div className={down ? "track track-two" : "track"} key={name}>
            <div className="track-reading">
              <h2>{name}</h2>
              <Reading track={track} point={shown} stats={stats} strained={strained.has(up)} />
            </div>
            <div className="track-plot" onPointerDown={point}>
              <svg viewBox="0 0 1000 100" preserveAspectRatio="none" aria-hidden="true">
                {sides.map(([measure, reach]) =>
                  stretches(points, measure, everyMs).map((stretch) => {
                    const { line, area } = draw(stretch, from, most, base, reach);
                    return (
                      <g key={`${measure} ${stretch[0].t}`}>
                        <path className="track-area" d={area} />
                        <path className="track-line" d={line} />
                      </g>
                    );
                  }),
                )}
              </svg>
              {stats ? <span className="track-most">{down ? roundRate(most) : "100%"}</span> : null}
              {moment ? <span className="track-moment" style={{ left: place(moment.t) }} /> : null}
              {shown
                ? sides.map(([measure, reach]) => {
                    const value = shown[measure];
                    return value === null ? null : (
                      <span
                        key={measure}
                        className="track-dot"
                        style={{ left: place(shown.t), top: `${base + reach * Math.min(1, Math.max(0, value / most))}%` }}
                      />
                    );
                  })
                : null}
            </div>
          </div>
        );
      })}
      {since ? <p className="timeline-since">Redgres measures while it runs, and began at {clock(since).slice(0, 5)} UTC.</p> : null}
    </section>
  );
}

function Reading({ track, point, stats, strained }: { track: Track; point: Point | null; stats: Stats | null; strained: boolean }) {
  if (!point || !stats) {
    // Built like the numbers, so that nothing moves when they arrive.
    return track.down ? (
      track.words.map((word) => (
        <p className="track-rate" key={word}>
          <b>
            <span className="loading-line" />
          </b>
        </p>
      ))
    ) : (
      <>
        <p className="track-value">
          <span className="loading-line" />
        </p>
        <p className="track-detail">
          <span className="loading-line" />
        </p>
      </>
    );
  }
  if (track.down) {
    const values = [point[track.up], point[track.down]];
    if (values.every((value) => value === null)) {
      return <p className="muted-copy">{notMeasured}</p>;
    }
    return values.map((value, index) => (
      <p className="track-rate" key={track.words[index]}>
        <b>{value === null ? "–" : rate(value)}</b> {track.words[index]}
      </p>
    ));
  }
  const value = point[track.up];
  if (value === null) {
    return <p className="muted-copy">{notMeasured}</p>;
  }
  const cores = stats.cpu?.cores;
  const total = stats.memory?.total_bytes;
  return (
    <>
      <p className={strained ? "track-value track-value-strained" : "track-value"}>{share(value)}</p>
      {track.up === "cpu" && cores ? <p className="track-detail">of {cores === 1 ? "1 core" : `${cores} cores`}</p> : null}
      {track.up === "memory" && total ? <p className="track-detail">{sizeOf((value / 100) * total, total)}</p> : null}
    </>
  );
}

/** One moment in words, for whoever does not see the charts. */
function spoken(point: Point): string {
  const parts = tracks.map(({ name, up, down, words }) => {
    const sides: [Measure, string][] = [[up, words[0]]];
    if (down) {
      sides.push([down, words[1] ?? ""]);
    }
    const values = sides.map(([measure, word]) => {
      const value = point[measure];
      return value === null ? `${word} not measured` : `${down ? rate(value) : share(value)} ${word}`;
    });
    return `${name} ${values.join(", ")}`;
  });
  return `${clock(point.t)} UTC. ${parts.join(". ")}.`.replaceAll("\u00a0", " ");
}
