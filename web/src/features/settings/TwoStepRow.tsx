import { useEffect, useRef, useState } from "react";
import { formatDay } from "../../text/auditText";
import { countOf } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import SettingRow from "./SettingRow";
import { NewCodesDialog, TurnOffDialog, TurnOnDialog } from "./TwoStepDialogs";
import type { useTwoStep } from "./useTwoStep";

/** With so few left, new recovery codes are what the row is about. */
const fewCodes = 3;

type TwoStepRowProps = {
  csrf: string;
  answer: ReturnType<typeof useTwoStep>;
  onSelectArticle: (id: string, place?: string) => void;
};

/** The second step of the sign-in: whether it is on, and the ways to change that. */
export default function TwoStepRow({ csrf, answer, onSelectArticle }: TwoStepRowProps) {
  const { state, error, readAgain } = answer;
  const [opened, setOpened] = useState<"on" | "off" | "codes" | null>(null);
  const rowRef = useRef<HTMLDivElement>(null);
  const openerRef = useRef<HTMLElement>(null);
  const on = state?.on;
  const before = useRef(on);

  function open(what: "on" | "off" | "codes", opener: HTMLElement) {
    openerRef.current = opener;
    setOpened(what);
  }

  // The button that was pressed had the focus again, and has made room for others.
  useEffect(() => {
    if (before.current !== undefined && before.current !== on && document.activeElement === document.body) {
      rowRef.current?.focus({ preventScroll: true });
    }
    before.current = on;
  }, [on]);

  // Always, because an answer can get lost: the server did it, and the dialog does not know.
  function close() {
    setOpened(null);
    readAgain();
  }

  const left = state?.recovery_codes_left ?? 0;
  const about = state?.on ? (
    <>
      On since {formatDay(state.since ?? "")}. After your password, the sign-in asks for a code from the app on your phone.{" "}
      {left === 0 ? "No recovery code is left." : `${countOf(left, "recovery code")} left for the day your phone is gone.`}
    </>
  ) : (
    <>
      After your password, the sign-in asks for a code from an app on your phone. Somebody who learns your password cannot get in with it alone.{" "}
      <button type="button" className="doc-link" onClick={() => onSelectArticle("your-account", headingPlace("The second step"))}>
        How it works
      </button>
    </>
  );

  return (
    <div ref={rowRef} tabIndex={-1}>
      <SettingRow id="setting-two-step" name="Second step at sign-in" about={about} problem={error} wide>
        {error ? (
          <button type="button" className="text-button" onClick={readAgain}>
            Try again
          </button>
        ) : state === null ? (
          <span className="loading-line" aria-hidden="true" />
        ) : state.on ? (
          <div className="setting-actions">
            <button type="button" className={left <= fewCodes ? "primary-button" : "text-button"} onClick={(event) => open("codes", event.currentTarget)}>
              New recovery codes
            </button>
            <button type="button" className="text-button" onClick={(event) => open("off", event.currentTarget)}>
              Turn off
            </button>
          </div>
        ) : (
          <button type="button" className="text-button" aria-describedby="setting-two-step-about" onClick={(event) => open("on", event.currentTarget)}>
            Turn on
          </button>
        )}
      </SettingRow>
      {opened === "on" ? <TurnOnDialog csrf={csrf} returnFocusRef={openerRef} onClose={close} /> : null}
      {opened === "off" ? <TurnOffDialog csrf={csrf} returnFocusRef={openerRef} onClose={close} /> : null}
      {opened === "codes" ? <NewCodesDialog csrf={csrf} returnFocusRef={openerRef} onClose={close} /> : null}
    </div>
  );
}
