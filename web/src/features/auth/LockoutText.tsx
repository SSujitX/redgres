import type { useLockout } from "./useLockout";

export default function LockoutText({ id, lockout }: { id: string; lockout: ReturnType<typeof useLockout> }) {
  return (
    <>
      {lockout.text ? (
        <p id={id} className={lockout.locked ? "form-warning metric" : "muted-copy"} aria-hidden="true">
          {lockout.text}
        </p>
      ) : null}
      <p className="visually-hidden" role="status">
        {lockout.announcement}
      </p>
    </>
  );
}
