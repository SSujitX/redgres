import { useLayoutEffect, useRef, useState } from "react";
import type { CareRun } from "../../api/server";
import Icon from "../../components/icons";
import type { SectionId, UpdatesPart } from "../../nav";
import { isBusy } from "../server/careText";
import RunPanel, { RunningRun } from "../server/RunPanel";

type ExtensionRunProps = {
  run: CareRun;
  silentSince: number;
  /** How it ended when it worked, in one sentence. */
  result: string;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
  onOpenUpdates: (part: UpdatesPart) => void;
};

/**
 * What the owner started in the row of an extension: how far it is, and how it ended. As long as there is something
 * to read it stays in view beside a long list of databases, where the button may stand far below it.
 */
export default function ExtensionRun({ run, silentSince, result, onNavigate, onSelectArticle, onOpenUpdates }: ExtensionRunProps) {
  const inOneDatabase = run.action === "extension-on" || run.action === "extension-off";
  const busy = isBusy(run);
  /** One sentence that another replaces in a moment. */
  const short = busy ? inOneDatabase : !run.failed;
  /**
   * How high the highest of these sentences was. On a phone some take two lines and some one, and with the same height
   * for all of them the databases below stay where they are.
   */
  const [height, setHeight] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (short && box.current) {
      setHeight(box.current.getBoundingClientRect().height);
    }
  });

  return (
    <div ref={box} className={short && !busy ? "ext-told" : "ext-told ext-told-stays"} style={short && height > 0 ? { minHeight: height } : undefined}>
      {busy ? (
        <RunningRun key={run.id} run={run} silentSince={silentSince} short={inOneDatabase} />
      ) : run.failed ? (
        <RunPanel
          key={run.id}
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
        <section key={run.id} className="care-run care-run-short ext-result" aria-label="Last action">
          <p className="care-run-title" role="status">
            <Icon name="ok" size={18} />
            {result}
          </p>
        </section>
      )}
    </div>
  );
}
