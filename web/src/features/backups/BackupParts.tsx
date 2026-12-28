import { Fragment, type ReactNode } from "react";
import type { MissingPart } from "../../api/backups";
import { IsolatedText } from "../../components/AuditText";
import CopyCommand from "../../components/CopyCommand";
import Icon, { type IconName } from "../../components/icons";
import { tunnelAddress, tunnelCommand } from "../../connection";
import type { SectionId, UpdatesPart } from "../../nav";
import { headingPlace } from "../docs/places";
import { duration } from "../server/words";
import { moment, whyPart, type Phrase, type Way } from "./backupText";

/** The ways from here to other pages. */
export type Go = {
  onNavigate: (id: SectionId) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onSelectDatabase: (name: string) => void;
};

/** The name of a database, which wraps where a name may. */
export function Name({ value }: { value: string }) {
  return <IsolatedText value={value} identifier />;
}

/** "a, b and c". Of many only the first, except where nothing else tells the rest. */
export function Names({ values, all = false }: { values: readonly string[]; all?: boolean }) {
  const shown = values.length > 4 && !all ? values.slice(0, 3) : values;
  const more = values.length - shown.length;
  return shown.map((value, index) => (
    <Fragment key={value}>
      {index === 0 ? "" : index === shown.length - 1 && more === 0 ? " and " : ", "}
      <Name value={value} />
      {index === shown.length - 1 && more > 0 ? ` and ${more} more` : ""}
    </Fragment>
  ));
}

/** Where the documentation has the command that makes such a database one of Redgres. */
const handOver = ["postgres-databases", headingPlace("A database that was made by hand")] as const;

/** Databases that nobody made with Redgres. `lacking` says in what they are missing. */
export function BroughtIn({ names, lacking, go }: { names: readonly string[]; lacking: string; go: Pick<Go, "onSelectArticle"> }) {
  const one = names.length === 1;
  return (
    <>
      <Names values={names} /> {one ? "was" : "were"} made by hand. {lacking} without {one ? "it, so it does" : "them, so they do"} not come to a new server.{" "}
      <button type="button" className="link-button" onClick={() => go.onSelectArticle(...handOver)}>
        How to hand {one ? "it" : "them"} over
      </button>
    </>
  );
}

/** Redis, the account or the audit log of the old server, when they did not come along. */
export function MissingParts({ parts, go }: { parts: readonly MissingPart[]; go: Omit<Go, "onSelectDatabase"> }) {
  return parts.map((part) => {
    const { text, way } = whyPart(part);
    return (
      <p key={part.name} className="care-run-step">
        {text}
        <WayButton way={way} go={go} />
      </p>
    );
  });
}

export function Said({ text }: { text: Phrase }) {
  return typeof text === "string"
    ? text
    : text.map((part, index) => <Fragment key={index}>{typeof part === "string" ? part : <Names values={part} />}</Fragment>);
}

export function WayButton({ way, go }: { way: Way | undefined; go: Omit<Go, "onSelectDatabase"> }) {
  if (!way) {
    return null;
  }
  const ways: Record<Way, [string, () => void]> = {
    room: ["Make room", () => go.onOpenUpdates("clean")],
    updates: ["Updates and clean-up", () => go.onNavigate("updates")],
    logs: ["Open the logs", () => go.onNavigate("logs")],
    memory: ["Give Redis more", () => go.onSelectArticle("redis-keys", headingPlace("If Redis is full"))],
    move: ["How to move to a new server", () => go.onSelectArticle("move-server")],
    strings: ["How to do that", () => go.onSelectArticle("move-server", headingPlace("If a database has the old strings"))],
    "by-hand": ["Restore by hand", () => go.onSelectArticle("restore-by-hand")],
    hypertables: ["How to do that", () => go.onSelectArticle("restore-by-hand", headingPlace("A database with TimescaleDB"))],
    extensions: ["Open Extensions", () => go.onNavigate("postgres-extensions")],
  };
  const [words, follow] = ways[way];
  return (
    <>
      {" "}
      <button type="button" className="link-button" onClick={follow}>
        {words}
      </button>
    </>
  );
}

const looks = {
  done: { look: "care-run-done", icon: "ok" },
  partly: { look: "care-run-partly", icon: "warning" },
  stopped: { look: "", icon: "info" },
  failed: { look: "care-run-failed", icon: "error" },
} satisfies Record<string, { look: string; icon: IconName }>;

type EndedProps = {
  kind: keyof typeof looks;
  title: ReactNode;
  startedAt?: string | null;
  endedAt?: string | null;
  children?: ReactNode;
};

/** How something ended, as long as that is news. */
export function Ended({ kind, title, startedAt = null, endedAt = null, children }: EndedProps) {
  const { look, icon } = looks[kind];
  const took = Date.parse(endedAt ?? "") - Date.parse(startedAt ?? "");
  return (
    <section className={`care-run ${look}`.trim()} aria-label="What happened last">
      <p className="care-run-title" role={kind === "failed" ? "alert" : "status"}>
        <Icon name={icon} size={18} />
        <span>{title}</span>
      </p>
      {children}
      {endedAt ? (
        <p className="care-run-step backup-when">
          {moment(endedAt)}
          {took >= 1000 ? `, took ${duration(took)}` : ""}
        </p>
      ) : null}
    </section>
  );
}

/** Said in place of the fields for a password, where somebody could read it on its way. */
export function NotEncrypted({ go }: { go: Pick<Go, "onNavigate"> }) {
  return (
    <div className="backup-refusal">
      <p>
        This connection is not encrypted, and the passwords could be read on their way. Connect a domain, or open a tunnel
        from your own computer:
      </p>
      <CopyCommand text={tunnelCommand()} label="Copy the command that opens the tunnel" />
      <p>
        Keep that window open and go to <span className="identifier">{tunnelAddress}</span>
      </p>
      <p>
        <button type="button" className="link-button" onClick={() => go.onNavigate("domain")}>
          Open Domain &amp; Network
        </button>
      </p>
    </div>
  );
}
