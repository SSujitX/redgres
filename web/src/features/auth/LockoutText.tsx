import type { useLockout } from "./useLockout";

/** The sentence without its "Try again later.", where the wait itself is shown. */
export function lockoutMessage(message: string): string {
  return message.replace(/ Try again later\.$/, "");
}

type LockoutTextProps = {
  id: string;
  /** What went wrong. While the form is locked the wait follows in the same message. */
  message: string;
  lockout: ReturnType<typeof useLockout>;
};

/** One message for one fact: what went wrong and, after too many attempts, how long to wait. */
export default function LockoutText({ id, message, lockout }: LockoutTextProps) {
  return (
    <>
      {message ? (
        <p id={id} className="form-error" role="alert">
          {lockout.locked ? lockoutMessage(message) : message}
          {/* Changes every second, so it is for the eyes only. */}
          {lockout.locked ? (
            <span className="metric" aria-hidden="true">
              {" "}
              {lockout.text}
            </span>
          ) : null}
        </p>
      ) : lockout.text ? (
        <p id={id} className="muted-copy" aria-hidden="true">
          {lockout.text}
        </p>
      ) : null}
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </>
  );
}
