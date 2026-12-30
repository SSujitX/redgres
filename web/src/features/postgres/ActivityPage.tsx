import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { stopSession, type ActivitySession } from "../../api/activity";
import { errorMessage } from "../../api/client";
import Dialog from "../../components/Dialog";
import LiveButton from "../../components/LiveButton";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { headingPlace } from "../docs/places";
import { clock } from "../server/words";
import { ActivityReader } from "./ActivityReader";
import { arrange, type ActivityRow } from "./activityRows";
import ActivitySessions, { QueryText, type StopWay } from "./ActivitySessions";
import { almostFull, byHand, fewLocksLeft, lengths, situation, slowArticle, slowPlace } from "./activityText";
import { Connections, LargestTables, SlowQueries } from "./ActivityUse";

type ActivityPageProps = {
  csrf: string;
  onNavigate: (section: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onSelectDatabase: (name: string) => void;
};

const notStopped = "The server did not take the request, so nothing was stopped.";

/** What PostgreSQL does right now, who keeps others waiting, and what takes the most time and room (ADR-035). */
export default function ActivityPage({ csrf, onNavigate, onSelectArticle, onSelectDatabase }: ActivityPageProps) {
  const [reader] = useState(() => new ActivityReader());
  const { now, problem, lack, live } = useSyncExternalStore(reader.subscribe, reader.snapshot);
  const [rows, setRows] = useState<ActivityRow[]>([]);
  const headingRef = useRef<HTMLHeadingElement | null>(null);
  const listRef = useRef<HTMLUListElement | null>(null);

  useEffect(() => {
    reader.start();
    document.addEventListener("visibilitychange", reader.onVisibility);
    return () => {
      document.removeEventListener("visibilitychange", reader.onVisibility);
      reader.stop();
    };
  }, [reader]);

  useEffect(() => {
    if (now) {
      const still = isUsed(listRef.current);
      setRows((before) => arrange(now.sessions, before, still));
    }
  }, [now]);

  const [question, setQuestion] = useState<{ what: StopWay; session: ActivitySession } | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const opener = useRef<HTMLElement | null>(null);

  async function stop() {
    if (!question) {
      return;
    }
    const { what, session } = question;
    setSubmitting(true);
    setError("");
    const result = await stopSession(what, session.id, csrf).catch(() => null);
    setSubmitting(false);
    if (result?.status === 200) {
      setNote(stopWords[what].done(session, result.body.stopped === true));
    } else if (result?.status === 409) {
      // It is over already, so there is nothing left to ask about.
      setNote(errorMessage(result.body, notStopped));
    } else {
      setError(errorMessage(result?.body ?? {}, notStopped));
      return;
    }
    // Its row loses the buttons in a moment. The note about it stands right below the heading.
    opener.current = headingRef.current;
    setQuestion(null);
    reader.look();
  }

  const lost = live === "retrying";
  const whatToDo = (about: "connections" | "locks") => (
    <button type="button" className="link-button" onClick={() => onSelectArticle(slowArticle, slowPlace(about))}>
      What to do
    </button>
  );
  return (
    <article className="activity-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Activity</h1>
            <p>
              {now === null
                ? "What PostgreSQL does right now, and what makes it slow."
                : lost
                  ? `What you see is from ${clock(Date.parse(now.at))} UTC. This page keeps asking.`
                  : situation(rows)}
            </p>
          </div>
          <LiveButton live={live} disabled={now === null} onFollow={(following) => reader.follow(following)} />
        </div>
      </header>
      {problem ? (
        <p className="form-warning" role="alert">
          {problem} {lack ? whatToDo(lack) : null}
        </p>
      ) : null}
      {now && !lost && almostFull(now) ? (
        <p className="form-warning" role="status">
          Almost all connections are in use. When none is left, websites get an error instead of an answer. {whatToDo("connections")}
        </p>
      ) : null}
      {now && !lost && fewLocksLeft(now) ? (
        <p className="form-warning" role="status">
          The room for locks is {now.locks.percent}% used. All databases share it. When it is used up, every website gets errors. {whatToDo("locks")}
        </p>
      ) : null}
      {now && !now.sees_all ? (
        <p className="form-warning">
          PostgreSQL shows Redgres only the connections of your projects, and not those of others.{" "}
          <button type="button" className="link-button" onClick={() => onSelectArticle(slowArticle, slowPlace("rights"))}>
            How to change that
          </button>
        </p>
      ) : null}
      {now === null ? (
        problem ? null : (
          <Loading />
        )
      ) : (
        <>
          <div className="activity-now" data-stale={lost || undefined}>
            <ActivitySessions
              rows={rows}
              more={now.more}
              note={note}
              headingRef={headingRef}
              listRef={listRef}
              onSelectByHand={() => onSelectArticle(byHand.article, headingPlace(byHand.heading))}
              onStop={(what, session, from) => {
                opener.current = from;
                setNote("");
                setError("");
                setQuestion({ what, session });
              }}
            />
            <Connections now={now} onSelectDatabase={onSelectDatabase} />
          </div>
          <SlowQueries onNavigate={onNavigate} onSelectArticle={onSelectArticle} />
          <LargestTables onSelectArticle={onSelectArticle} onSelectDatabase={onSelectDatabase} />
        </>
      )}
      {question ? (
        <Dialog
          title={stopWords[question.what].title}
          intro={stopWords[question.what].intro}
          confirmLabel={stopWords[question.what].confirm}
          cancelLabel="Keep it running"
          danger
          submitting={submitting}
          error={error}
          returnFocusRef={opener}
          onCancel={() => setQuestion(null)}
          onConfirm={() => void stop()}
        >
          <dl className="activity-asked">
            <div>
              <dt>Database</dt>
              <dd className="identifier">{displayText(question.session.database)}</dd>
            </div>
            <div>
              <dt>User</dt>
              <dd className="identifier">{displayText(question.session.user)}</dd>
            </div>
            {lengths(question.session).map(([what, time]) => (
              <div key={what}>
                <dt>{what}</dt>
                <dd>{time}</dd>
              </div>
            ))}
          </dl>
          <QueryText session={question.session} />
        </Dialog>
      ) : null}
    </article>
  );
}

/** The owner points at something in it, or is at one of its buttons: then nothing may move under the hand. */
function isUsed(list: HTMLElement | null): boolean {
  if (list === null) {
    return false;
  }
  // Where there is no mouse, the last thing that was touched counts as hovered for ever.
  const hovered = window.matchMedia?.("(hover: hover)").matches && list.matches(":hover");
  return hovered || list.contains(document.activeElement);
}

const nameOf = ({ user, database }: ActivitySession) => `${displayText(user)} in ${displayText(database)}`;

const stopWords: Record<StopWay, { title: string; intro: string; confirm: string; done: (session: ActivitySession, stopped: boolean) => string }> = {
  cancel: {
    title: "Cancel this query?",
    intro: "Its program gets an error and stays connected. What it has changed and not saved yet is undone, also by queries before this one.",
    confirm: "Cancel query",
    done: (session, stopped) =>
      stopped
        ? `The query of ${nameOf(session)} was canceled.`
        : `PostgreSQL was asked to cancel the query of ${nameOf(session)}, and it still runs. Undoing its changes can take a while.`,
  },
  end: {
    title: "End this connection?",
    intro: "Its program loses the connection. What it has changed and not saved yet is undone. Most websites connect again by themselves.",
    confirm: "End connection",
    done: (session, stopped) =>
      stopped
        ? `The connection of ${nameOf(session)} has ended.`
        : `PostgreSQL was asked to end the connection of ${nameOf(session)}, and it is still there. Undoing its changes can take a while.`,
  },
};

function Loading() {
  return (
    <section className="activity-loading" aria-busy="true">
      <h2>Right now</h2>
      <p className="visually-hidden" role="status">
        Asking PostgreSQL what it does.
      </p>
      <span className="loading-line" />
      <span className="loading-line" />
    </section>
  );
}
