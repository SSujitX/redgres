import { useState, type ReactNode, type RefObject } from "react";
import type { CarePart, CareState } from "../../api/server";
import CopyCommand from "../../components/CopyCommand";
import { headingPlace } from "../docs/places";
import CareDialog, { type CareQuestion } from "./CareDialog";
import { isBusy, lookFailure, partOrder, parts, runFailure, runTitle, startHelper } from "./careText";
import { PartRow } from "./CleanUp";
import MissingHelper from "./MissingHelper";
import type { ServerCare } from "./useCare";
import { plainSize, sinceThen } from "./words";

type Unused = CareState["clean"][number];

type FreeUpProps = {
  csrf: string;
  server: ServerCare;
  /** A disk is full, and the memory makes no room there. */
  forDisk: boolean;
  returnFocusRef: RefObject<HTMLElement | null>;
  onStarted: () => void;
  onSelectArticle: (id: string, place?: string) => void;
  onCancel: () => void;
};

const title = "Free up memory and disk";
const order: CarePart[] = ["memory", ...partOrder];

/**
 * Asks what to give back, with the size of each part: the memory first, then everything on the
 * disk that nothing needs. It always shows what the server says now. Where nothing can be freed
 * it says why.
 */
export default function FreeUp({ csrf, server, forDisk, returnFocusRef, onStarted, onSelectArticle, onCancel }: FreeUpProps) {
  const [left, setLeft] = useState<CarePart[]>(forDisk ? ["memory"] : []);
  /** What stood here when the server said that it was old. */
  const [before, setBefore] = useState<Unused[] | null>(null);
  const state = server.care?.state ?? null;
  const all = order.flatMap((part) => state?.clean.find((item) => item.part === part) ?? []);
  const rows = all.filter((item) => item.count > 0 || before?.some(({ part }) => part === item.part));
  const chosen = rows.filter((item) => item.count > 0 && !left.includes(item.part)).map(({ part }) => part);
  const onDisk = rows.some(({ part }) => part !== "memory");
  const nothing = whyNothing(server, forDisk, forDisk ? onDisk : rows.length > 0, onSelectArticle);

  const question: CareQuestion = nothing ?? {
    title: `${title}?`,
    intro: `No program is stopped. Your databases, backups, logs and settings are not touched.${
      forDisk ? " Memory is left out, because it makes no room on the disk." : ""
    }`,
    confirm: "Free up",
    request: { action: "clean", plan: state?.plan ?? "", parts: chosen },
    incomplete: chosen.length === 0,
    children: (
      <div>
        <ul className="care-rows">
          {rows.map((item) => (
            <PartRow
              key={item.part}
              item={item}
              was={before ? was(item, before) : ""}
              chosen={chosen.includes(item.part)}
              busy={false}
              onToggle={(take) => setLeft((now) => (take ? now.filter((part) => part !== item.part) : [...now, item.part]))}
            />
          ))}
        </ul>
        {state && onDisk ? <p className="care-note">Looked at the disk {sinceThen(state.at)}.</p> : null}
      </div>
    ),
  };

  return (
    <CareDialog
      csrf={csrf}
      question={question}
      follows
      returnFocusRef={returnFocusRef}
      onStarted={(id, request) => {
        server.accept(id, request);
        // A look brings what this window is waiting for.
        if (request.action !== "check") {
          onStarted();
        }
      }}
      onOutdated={() => {
        setBefore(rows);
        server.look();
      }}
      onCancel={onCancel}
    />
  );
}

/** How a part differs from what stood here before. The memory changes all the time, which says nothing. */
function was(item: Unused, before: Unused[]): string {
  if (item.part === "memory") {
    return "";
  }
  const old = before.find(({ part }) => part === item.part);
  if (!old || old.count === 0) {
    return "new";
  }
  if (plainSize(old.bytes) !== plainSize(item.bytes) || item.count === 0) {
    return `was ${plainSize(old.bytes)}`;
  }
  return old.count === item.count ? "" : `was ${old.count} ${old.count === 1 ? parts[item.part].one : parts[item.part].many}`;
}

/** Why there is nothing to choose from, and what to do about it. Null when there is. */
function whyNothing(
  { care, error, news }: ServerCare,
  forDisk: boolean,
  something: boolean,
  onSelectArticle: FreeUpProps["onSelectArticle"],
): CareQuestion | null {
  const say = (why: string, look = "", children: ReactNode = null): CareQuestion => ({
    title,
    intro: <span role="status">{why}</span>,
    confirm: look,
    request: look ? { action: "check" } : null,
    children,
  });
  if (error) {
    return say(error);
  }
  if (care === null) {
    return say("Asking the server what can be freed.");
  }
  if (!care.available) {
    return say("The helper on the server is missing.", "", <MissingHelper onSelectArticle={onSelectArticle} />);
  }
  const { run, state, lookFailed } = care;
  if (run && isBusy(run)) {
    return say(
      run.action === "check"
        ? "Looking at the server. This can take a minute."
        : `The server is at work already: ${lower(runTitle(run))}. Wait until that is done.`,
    );
  }
  if (lookFailed === "not_supported") {
    return say("Redgres cannot clean up this system. Its own package manager can.");
  }
  if (something) {
    return null;
  }
  const failed = run?.action === "check" && run.failed && news && !lookFailed ? runFailure(run) : null;
  if (failed) {
    return say(
      failed.text,
      failed.next === "helper" ? "" : "Look again",
      failed.next === "helper" ? <CopyCommand text={startHelper} label="Copy the command that starts the helper" /> : null,
    );
  }
  if (!state) {
    return say(lookFailed ? lookFailure(lookFailed) : "Nobody has looked at this server yet. Redgres does it once a day.", "Look now");
  }
  return say(
    `${forDisk ? "There is nothing to remove from the disk." : "There is nothing to free right now."} Looked at the disk ${sinceThen(state.at)}.`,
    "Look again",
    forDisk ? (
      <p>
        <button type="button" className="doc-link" onClick={() => onSelectArticle("disk-space", headingPlace("If the disk is full"))}>
          What else helps when the disk is full
        </button>
      </p>
    ) : null,
  );
}

function lower(text: string): string {
  return text.charAt(0).toLowerCase() + text.slice(1);
}
