import type { SignInBefore } from "../../api/auth";
import AddressText from "../../components/AddressText";
import { isThisServer } from "../../connection";
import type { SectionId } from "../../nav";
import { momentIn } from "../backups/backupText";

/** One quiet line: where the last sign-in came from, so that the owner sees one that was not theirs. */
export function LastSignIn({ last, onNavigate }: { last: SignInBefore; onNavigate: (id: SectionId) => void }) {
  return (
    <p className="last-sign-in muted-copy">
      Last sign-in: {momentIn(last.at)}
      {isThisServer(last.address) ? (
        ", from the server itself, as through SSH"
      ) : last.address ? (
        <>
          , from <AddressText value={last.address} />
        </>
      ) : null}
      {last.failed > 0 ? `, ${last.failed} failed since then` : ""}.{" "}
      <button type="button" className="doc-link" onClick={() => onNavigate("audit")}>
        Audit
      </button>
    </p>
  );
}

/** Whoever got as far as the code knows the password. That is not quiet. */
export function PasswordKnown({ last, onChangePassword }: { last: SignInBefore; onChangePassword: () => void }) {
  return (
    <p className="form-warning">
      Since your last sign-in somebody typed your right password and did not get past the code, {last.hadPassword === 1 ? "once" : `${last.hadPassword} times`}.
      If that was not you,{" "}
      <button type="button" className="doc-link" onClick={onChangePassword}>
        change your password
      </button>
      .
    </p>
  );
}
