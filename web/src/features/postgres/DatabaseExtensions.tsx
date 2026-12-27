import { useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchExtensions, type Extensions } from "../../api/extensions";
import { IsolatedText } from "../../components/AuditText";
import LoadProblem from "../../components/LoadProblem";
import type { SectionId } from "../../nav";

const missing = "the extensions of this database cannot be listed";

type Found =
  | { kind: "waiting" }
  | { kind: "problem"; text: string }
  /** No names when PostgreSQL said nothing about this database, or when the list of the server does not hold it. */
  | { kind: "known"; names: string[] | "unasked" | "absent" };

/** What is on in one database: first what the page Extensions offers, then what somebody added by hand. */
function namesFor(db: string, answer: Extensions): string[] | "unasked" | "absent" {
  const database = answer.databases.find(({ name }) => name === db);
  if (!database) {
    return "absent";
  }
  if (!database.known) {
    return "unasked";
  }
  return [...answer.extensions.filter(({ databases }) => databases.some(({ name }) => name === db)).map(({ name }) => name), ...database.others];
}

/**
 * The extensions that are on in the open database, with the way to the page that changes them. It stands in a
 * part that is closed at first, and asks the server only when that part is opened.
 */
export default function DatabaseExtensions({ db, onNavigate }: { db: string; onNavigate: (id: SectionId) => void }) {
  const rootRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [found, setFound] = useState<Found>({ kind: "waiting" });

  useEffect(() => {
    const part = rootRef.current?.closest("details");
    if (!part) {
      setOpen(true);
      return;
    }
    const onToggle = () => setOpen(part.open);
    onToggle();
    part.addEventListener("toggle", onToggle);
    return () => part.removeEventListener("toggle", onToggle);
  }, []);

  useEffect(() => {
    if (!open) {
      return;
    }
    const controller = new AbortController();
    fetchExtensions(false, controller.signal, missing)
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (!result.extensions) {
          setFound({ kind: "problem", text: result.problem });
        } else if (!result.extensions.postgres) {
          setFound({ kind: "problem", text: `PostgreSQL did not answer, so ${missing}.` });
        } else {
          setFound({ kind: "known", names: namesFor(db, result.extensions) });
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setFound({ kind: "problem", text: loadMessage(null, missing) });
        }
      });
    return () => controller.abort();
  }, [open, db, attempt]);

  return (
    <div ref={rootRef} className="db-extensions">
      {found.kind === "problem" ? (
        <LoadProblem
          text={found.text}
          onRetry={() => {
            setFound({ kind: "waiting" });
            setAttempt((count) => count + 1);
          }}
        />
      ) : (
        <p>
          {found.kind === "waiting" ? (
            <>
              {/* Nothing is asked, and so nothing said, as long as the part is closed. */}
              {open ? (
                <span className="visually-hidden" role="status">
                  Loading the extensions of this database.
                </span>
              ) : null}
              <span className="loading-line" />
            </>
          ) : found.names === "unasked" ? (
            "PostgreSQL could not be asked about this database."
          ) : found.names === "absent" ? (
            "Which are on in this database is not known here."
          ) : found.names.length === 0 ? (
            "None is on."
          ) : (
            <>
              On:{" "}
              {found.names.map((name, index) => (
                <span key={name}>
                  {index > 0 ? ", " : ""}
                  <IsolatedText value={name} identifier />
                </span>
              ))}
              .
            </>
          )}
        </p>
      )}
      <button type="button" className="text-button" onClick={() => onNavigate("postgres-extensions")}>
        Open Extensions
      </button>
    </div>
  );
}
