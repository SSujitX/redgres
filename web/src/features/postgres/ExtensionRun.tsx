import { useLayoutEffect, useRef, useState, type RefObject } from "react";
import type { CareRun } from "../../api/server";
import Icon from "../../components/icons";
import type { SectionId, UpdatesPart } from "../../nav";
import { Said } from "../backups/BackupParts";
import type { Phrase } from "../backups/backupText";
import { isBusy } from "../server/careText";
import RunPanel, { RunningRun } from "../server/RunPanel";

type ExtensionRunProps = {
  run: CareRun;
  silentSince: number;
  /** How it ended when it worked, in one sentence. */
  result: Phrase;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
};

/**
 * The panel stays in view over a long list. However high it is, a button of the list that has the focus stands below it:
 * the styles take its height from here for what the keyboard goes to, and the button that was pressed is moved out when
 * the panel would come to lie over it.
 */
function useClearOf(box: RefObject<HTMLDivElement | null>) {
  useLayoutEffect(() => {
    const panel = box.current;
    if (!panel || typeof ResizeObserver === "undefined") {
      return;
    }
    let frame = 0;
    const observer = new ResizeObserver(() => {
      panel.parentElement?.style.setProperty("--told", `${panel.offsetHeight}px`);
      cancelAnimationFrame(frame);
      // The browser first holds the list where it was, for which it takes until the next frame.
      frame = requestAnimationFrame(() => {
        const focused = document.activeElement;
        if (!focused || !panel.nextElementSibling?.contains(focused)) {
          return;
        }
        const [over, below] = [panel.getBoundingClientRect(), focused.getBoundingClientRect()];
        if (below.top < over.bottom && below.bottom > over.top) {
          focused.scrollIntoView({ block: "nearest" });
        }
      });
    });
    observer.observe(panel);
    return () => {
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [box]);
}

/**
 * What the owner started in the row of an extension: how far it is, and how it ended. As long as there is something
 * to read it stays in view beside a long list of databases, where the button may stand far below it. Every run has one
 * of its own (its id is the key), because it keeps the height of its longest sentence.
 */
export default function ExtensionRun({ run, silentSince, result, onNavigate, onSelectArticle, onOpenUpdates }: ExtensionRunProps) {
  const inOneDatabase = run.action === "extension-on" || run.action === "extension-off" || (run.action === "extension-update" && run.targets?.length === 1);
  const busy = isBusy(run);
  /** One sentence that another replaces in a moment. */
  const short = busy ? inOneDatabase : !run.failed;
  /**
   * How high the highest of these sentences was. On a phone some take two lines and some one, and with the same height
   * for all of them the databases below stay where they are.
   */
  const [height, setHeight] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  // eslint-disable-next-line react-hooks/exhaustive-deps -- after every sentence, and the height is the same then
  useLayoutEffect(() => {
    if (short && box.current) {
      setHeight(box.current.getBoundingClientRect().height);
    }
  });
  useClearOf(box);

  return (
    <div ref={box} className={short && !busy ? "ext-told" : "ext-told ext-told-stays"} style={short && height > 0 ? { minHeight: height } : undefined}>
      {busy ? (
        <RunningRun run={run} silentSince={silentSince} short={inOneDatabase} />
      ) : run.failed ? (
        <RunPanel
          run={run}
          silentSince={silentSince}
          news
          rebootNeeded={false}
          place="extensions"
          onNavigate={onNavigate}
          onSelectArticle={onSelectArticle}
          onCleanUp={() => onOpenUpdates("clean")}
          onRestart={() => onOpenUpdates("restart")}
        />
      ) : (
        <section className="care-run care-run-short ext-result" aria-label="Last action">
          <p className="care-run-title" role="status">
            <Icon name="ok" size={18} />
            <span>
              <Said text={result} />
            </span>
          </p>
        </section>
      )}
    </div>
  );
}
