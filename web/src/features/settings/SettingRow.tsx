import type { ReactNode } from "react";

type SettingRowProps = {
  /** The control names itself with `${id}-name` and explains itself with `${id}-about`. */
  id: string;
  name?: string;
  about: ReactNode;
  /** Why the last change was not made. */
  problem?: string;
  /** A control that needs a line of its own on a narrow page. */
  wide?: boolean;
  children: ReactNode;
};

/** One setting: its name and what it means on the left, what changes it at the right edge. */
export default function SettingRow({ id, name, about, problem = "", wide = false, children }: SettingRowProps) {
  return (
    <div className={wide ? "setting-row setting-row-wide" : "setting-row"}>
      <div>
        {name ? <h3 id={`${id}-name`}>{name}</h3> : null}
        {about === null ? null : (
          <p id={`${id}-about`} className="muted-copy">
            {about}
          </p>
        )}
        {problem ? (
          <p id={`${id}-problem`} className="field-problem" role="alert">
            {problem}
          </p>
        ) : null}
      </div>
      {children}
    </div>
  );
}
