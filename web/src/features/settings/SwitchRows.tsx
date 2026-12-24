import { useState } from "react";
import type { ChangeKind } from "../../api/settings";
import { permissions, type ChangePermissions } from "../data/useChangeSwitches";
import Missing from "./Missing";
import SettingRow from "./SettingRow";

type SwitchRowsProps = {
  kinds: ChangeKind[];
  changes: ChangePermissions;
  /** False while something above can still grow and push the switches away. Until then none can be used. */
  still: boolean;
};

/** What this console may do to stored data. Allowing takes the password, taking it back does not. */
export default function SwitchRows({ kinds, changes, still }: SwitchRowsProps) {
  const [problem, setProblem] = useState<{ kind: ChangeKind; text: string } | null>(null);

  if (changes.failure) {
    return (
      <li>
        <Missing>The switches are not loaded.</Missing>
      </li>
    );
  }

  return kinds.map((kind) => {
    const found = changes.switches?.find((item) => item.name === kind);
    const fixed = found?.set_by === "server";
    const id = `setting-${kind}`;
    const failed = problem?.kind === kind ? problem.text : "";
    return (
      <li key={kind} aria-busy={changes.switches === null}>
        <SettingRow
          id={id}
          name={permissions[kind].label}
          about={
            fixed
              ? `${found.allowed ? "Turned on" : "Turned off"} in the settings of this server.`
              : permissions[kind].about
          }
          problem={failed}
        >
          <button
            type="button"
            role="switch"
            className="switch"
            aria-checked={found?.allowed === true}
            aria-labelledby={`${id}-name`}
            aria-describedby={failed ? `${id}-about ${id}-problem` : `${id}-about`}
            disabled={!found || fixed || !still}
            onClick={(event) => {
              setProblem(null);
              if (found?.allowed) {
                void changes.turnOff(kind).then((text) => setProblem(text ? { kind, text } : null));
              } else {
                changes.withPermission(kind, event.currentTarget, () => {});
              }
            }}
          >
            <span />
          </button>
        </SettingRow>
      </li>
    );
  });
}
