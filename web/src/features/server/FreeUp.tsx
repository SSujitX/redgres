import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import type { CarePart, CareState } from "../../api/server";
import CopyCommand from "../../components/CopyCommand";
import { headingPlace } from "../docs/places";
import CareDialog, { type CareQuestion } from "./CareDialog";
import { failedLook, isBusy, lookFailure, memoryWait, partOrder, parts, runFailure, runTitle, startHelper } from "./careText";
import { PartRow } from "./CleanUp";
import MissingHelper from "./MissingHelper";
import { noAnswer, type ServerCare } from "./useCare";
import { plainSize, plainText, sinceThen } from "./words";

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
 * it says why. Memory that was freed a moment ago has to wait, and the rest does not.
 */
export default function FreeUp({ csrf, server, forDisk, returnFocusRef, onStarted, onSelectArticle, onCancel }: FreeUpProps) {
  const [left, setLeft] = useState<CarePart[]>(forDisk ? ["memory"] : []);
  /** What stood here when the server said that it was old. */
  const [before, setBefore] = useState<Unused[] | null>(null);
  const list = useRef<HTMLUListElement>(null);
  const showList = useRef(false);
  const state = server.care?.state ?? null;
  const memoryFrom = server.care?.memoryFrom ?? null;
  const waits = memoryFrom !== null;
  const wait = memoryWait(useTimeLeft(memoryFrom));
  const all = order.flatMap((part) => state?.clean.find((item) => item.part === part) ?? []);
  const rows = all.filter((item) => item.count > 0 || before?.some(({ part }) => part === item.part));
  const chosen = rows
    .filter((item) => item.count > 0 && !left.includes(item.part) && !(waits && item.part === "memory"))
    .map(({ part }) => part);
  const onDisk = rows.some(({ part }) => part !== "memory");
  const nothing = whyNothing(server, forDisk, wait, onDisk || (!forDisk && !waits && rows.length > 0), onSelectArticle);

  // When the wait is over, the box can be checked. It does not check itself under the owner's hand.
  useEffect(() => {
    if (waits) {
      setLeft((now) => (now.includes("memory") ? now : [...now, "memory"]));
    }
  }, [waits]);

  // The message asks to look at the sizes again, so the new ones come into view, from the first on.
  useEffect(() => {
    if (showList.current) {
      showList.current = false;
      list.current?.focus({ preventScroll: true });
      list.current?.closest('[role="dialog"]')?.scrollTo?.({ top: 0 });
      list.current?.scrollIntoView?.({ block: "nearest" });
    }
  }, [state]);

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
        <ul ref={list} className="care-rows" tabIndex={-1} aria-label="What can be freed">
          {rows.map((item) => (
            <PartRow
              key={item.part}
              item={item}
              was={before ? was(item, before) : ""}
              wait={waits && item.part === "memory" ? `Freed ${wait.ago}. Possible again in ${wait.again}.` : ""}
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
        showList.current = true;
        server.look();
      }}
      onCancel={onCancel}
    />
  );
}

/** How long it is until then. It is said in minutes, so it changes with them. */
function useTimeLeft(until: number | null): number {
  const [, setNow] = useState(0);
  const left = until === null ? 0 : Math.max(0, until - Date.now());
  useEffect(() => {
    if (left > 0) {
      const timer = window.setTimeout(() => setNow(Date.now()), left % 60_000 || 60_000);
      return () => window.clearTimeout(timer);
    }
  });
  return left;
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
  { care, error, asking, news, look }: ServerCare,
  forDisk: boolean,
  wait: { ago: string; again: string },
  something: boolean,
  onSelectArticle: FreeUpProps["onSelectArticle"],
): CareQuestion | null {
  const say = (why: string, button = "", children: ReactNode = null, more = ""): CareQuestion => ({
    title,
    // What changes with the minutes is not announced each time.
    intro: (
      <>
        <span role="status">{why}</span>
        {more}
      </>
    ),
    confirm: button,
    request: button ? { action: "check" } : null,
    children,
  });
  const underWay = "Asking the server what can be freed.";
  if (error) {
    const why = error === noAnswer ? error : "Redgres could not find out what can be freed on this server.";
    return { ...say(asking ? underWay : why), confirm: "Try again", onAgain: look };
  }
  if (care === null) {
    return say(underWay);
  }
  if (!care.available) {
    return say("The helper on the server is missing.", "", <MissingHelper onSelectArticle={onSelectArticle} />);
  }
  const { run, state, lookFailed } = care;
  if (run && isBusy(run)) {
    return say(
      run.action === "check"
        ? "Looking at the server. This can take a minute."
        : `The server is at work already: ${lower(plainText(runTitle(run)))}. Wait until that is done.`,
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
      plainText(failed.text),
      failed.next === "helper" ? "" : "Look again",
      failed.next === "helper" ? <CopyCommand text={startHelper} label="Copy the command that starts the helper" /> : null,
    );
  }
  if (!state) {
    // Only a look that somebody asked for keeps its output.
    const output = failedLook(run, lookFailed) ? "Updates and clean-up shows the output, which names it." : "";
    return say(lookFailed ? lookFailure(lookFailed, output) : "Nobody has looked at this server yet. Redgres does it once a day.", "Look now");
  }
  if (care.memoryFrom !== null && !forDisk) {
    return say(
      "There is nothing to free right now.",
      "Look again",
      null,
      ` The memory was freed ${wait.ago} and can be freed again in ${wait.again}. Looked at the disk ${sinceThen(state.at)}.`,
    );
  }
  return say(
    `There is nothing to ${forDisk ? "remove from the disk. Looked" : "free right now. Looked at the disk"} ${sinceThen(state.at)}.`,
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
