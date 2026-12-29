import { useState, type RefObject } from "react";
import type { ActivitySession } from "../../api/activity";
import NameText from "../../components/NameText";
import { displayText } from "../../text/displayText";
import { shortened, type ActivityRow } from "./activityRows";
import { detail, keptWords, matter, runsNow } from "./activityText";

export type StopWay = "cancel" | "end";

type ActivitySessionsProps = {
  rows: ActivityRow[];
  /** There are more than the server sent. */
  more: boolean;
  /** What became of the last request to stop something. */
  note: string;
  /** Takes the focus when what had it is gone. */
  headingRef: RefObject<HTMLHeadingElement | null>;
  listRef: RefObject<HTMLUListElement | null>;
  onStop: (what: StopWay, session: ActivitySession, from: HTMLElement) => void;
  /** To what one can do about a user that was made by hand. */
  onSelectByHand: () => void;
};

/** What runs, waits or was left open, whoever keeps others waiting first. */
export default function ActivitySessions({ rows, more, note, headingRef, listRef, onStop, onSelectByHand }: ActivitySessionsProps) {
  const [whole, setWhole] = useState(false);
  const shown = whole ? rows : shortened(rows);
  const byPid = new Map(rows.map(({ session }) => [session.pid, session]));

  return (
    <section className="activity-sessions" aria-labelledby="activity-now-title">
      <h2 id="activity-now-title" ref={headingRef} tabIndex={-1}>
        Right now
      </h2>
      {note ? (
        <p className="activity-note" role="status">
          {note}
        </p>
      ) : null}
      {rows.length === 0 ? (
        <p className="muted-copy">Here you see queries that run for longer than a second, who keeps others waiting, and transactions that were left open.</p>
      ) : (
        <ul ref={listRef}>
          {shown.map((row) => (
            <Row key={row.key} row={row} named={(pid) => byPid.get(pid)} onStop={onStop} onSelectByHand={onSelectByHand} />
          ))}
        </ul>
      )}
      {rows.length > shown.length || whole ? (
        <button type="button" className="text-button quiet-button activity-more" aria-expanded={whole} onClick={() => setWhole(!whole)}>
          {whole ? "Show fewer" : `Show all ${rows.length}`}
        </button>
      ) : null}
      {more ? <p className="muted-copy activity-aside">There are more than these. PostgreSQL has a lot to do.</p> : null}
      {rows.some(({ session }) => session.query.includes("'…'")) ? (
        <p className="muted-copy activity-aside">Text in quotes is left out as '…', because it can be a password.</p>
      ) : null}
    </section>
  );
}

type RowProps = Pick<ActivitySessionsProps, "onStop" | "onSelectByHand"> & { row: ActivityRow; named: (pid: number) => ActivitySession | undefined };

function Row({ row, named, onStop, onSelectByHand }: RowProps) {
  const { session, under, ended } = row;
  const more = detail(row);
  const whose = `of ${displayText(session.user)} in ${displayText(session.database)}, process ${session.pid}`;
  return (
    <li className="activity-row" data-under={under || undefined} data-ended={ended > 0 || undefined}>
      <div className="activity-copy">
        <h3>{matter(row, named)}</h3>
        <p className="activity-who">
          {[session.database, session.user, session.program, session.client === "local" ? "" : session.client]
            .filter((word) => word !== "")
            .map((word, index) => (
              <span key={index} className="identifier bidi-isolate">
                <NameText value={word} />
              </span>
            ))}
          <span>process {session.pid}</span>
        </p>
        {more ? <p className="activity-detail">{more}</p> : null}
        <QueryText session={session} />
      </div>
      <div className="activity-acts">
        {ended > 0 ? null : session.may_end ? (
          <>
            {runsNow(session) ? (
              <button
                type="button"
                className="text-button"
                aria-label={`Cancel query ${whose}`}
                onClick={(event) => onStop("cancel", session, event.currentTarget)}
              >
                Cancel query
              </button>
            ) : null}
            <button
              type="button"
              className="text-button"
              aria-label={`End connection ${whose}`}
              onClick={(event) => onStop("end", session, event.currentTarget)}
            >
              End connection
            </button>
          </>
        ) : (
          <span className="muted-copy">
            {keptWords[session.who]}
            {session.who === "by_hand" ? (
              <>
                .{" "}
                <button
                  type="button"
                  className="link-button"
                  aria-label={`What to do about a user that was made by hand, for the connection ${whose}`}
                  onClick={onSelectByHand}
                >
                  What to do
                </button>
              </>
            ) : null}
          </span>
        )}
      </div>
    </li>
  );
}

/** The start of the query that runs, or of the last one of an open transaction. */
export function QueryText({ session: { query, cut, state } }: { session: ActivitySession }) {
  return query === "" ? null : (
    <p className="activity-query">
      {state === "running" ? null : <span className="muted-copy">Last query: </span>}
      <span className="identifier bidi-isolate">
        {displayText(query)}
        {cut ? " …" : ""}
      </span>
    </p>
  );
}
