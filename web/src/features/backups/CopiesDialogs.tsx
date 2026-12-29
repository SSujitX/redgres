import { useEffect, useId, useRef, useState, type Dispatch, type ReactNode, type RefObject, type SetStateAction } from "react";
import { errorMessage, type ApiErrorBody } from "../../api/client";
import { copiesKey, endCopies, saveCopies, testPlace, type Copies, type CopiesAnswer, type CopyPlace, type NewPlace, type PlaceKind } from "../../api/copies";
import Choice from "../../components/Choice";
import CopyCommand from "../../components/CopyCommand";
import Dialog from "../../components/Dialog";
import NameField from "../../components/NameField";
import { isPrivateConnection } from "../../connection";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import PasswordInput from "../auth/PasswordInput";
import BackupDialog from "./BackupDialog";
import { BroughtIn, NotEncrypted, Said, type Go } from "./BackupParts";
import { copiesPassword } from "./copiesPassword";
import { fieldProblems, hostKeyCommand, placePhrase, placeTrouble } from "./copiesText";
import FilePassword, { isFilePassword, shortest } from "./FilePassword";

type DialogProps = {
  csrf: string;
  go: Go;
  returnFocusRef: RefObject<HTMLElement | null>;
  onOutdated: () => void;
  onCancel: () => void;
};

type Refusal = NonNullable<ApiErrorBody["error"]>;

const keepChoices = [7, 14, 30, 60, 90, 180, 365];
const usualDays = 30;
/** What is wrong with a key that can do all but delete. */
const addsOnly = new Set(["list_refused", "delete_refused"]);
const title = "Copies away from this server";
const lost = "What you typed here is lost.";

/** A place without secrets, as a form begins with it. */
function formOf(place: CopyPlace | null): NewPlace {
  const { kind = "s3", address = "", folder = "", region = "", bucket = "", user = "", sign_in = "", host_key = "" } = place ?? {};
  return { kind, address, folder, region, bucket, user, sign_in: sign_in || "key", host_key, key_id: "", secret: "" };
}

/** Whether what opens the place can stay what it was. The server asks the same: a kept secret goes nowhere else. */
function isSameDoor(place: NewPlace, saved: CopyPlace | null): boolean {
  const tidy = (text: string) => text.trim().toLowerCase();
  return (
    saved !== null &&
    place.kind === saved.kind &&
    tidy(place.address) === tidy(saved.address) &&
    place.bucket.trim() === saved.bucket &&
    place.user.trim() === saved.user &&
    (place.kind === "s3" || (place.sign_in === saved.sign_in && place.host_key === saved.host_key))
  );
}

function isComplete(place: NewPlace, saved: CopyPlace | null): boolean {
  if (place.address.trim() === "") {
    return false;
  }
  const kept = isSameDoor(place, saved);
  if (place.kind === "s3") {
    const typed = [place.key_id.trim(), place.secret.trim()].filter(Boolean).length;
    return place.bucket.trim() !== "" && (typed === 2 || (kept && typed === 0));
  }
  return place.user.trim() !== "" && (place.sign_in === "key" || place.secret !== "" || kept);
}

/** A key that the other server showed. It goes by the address: another address has another one. */
type HostKey = { line: string; fingerprint: string; changed: boolean; accepted: boolean };

/** What is typed about a place, and what the server had against it. */
function usePlace(saved: CopyPlace | null) {
  const [place, setPlace] = useState(() => formOf(saved));
  const [problems, setProblems] = useState<Record<string, string>>({});
  const [hostKey, setHostKey] = useState<HostKey | null>(null);
  return {
    place,
    saved,
    problems,
    hostKey,
    setHostKey,
    isComplete: isComplete(place, saved) && (hostKey === null || hostKey.accepted),
    change: ((next) => {
      setPlace(next);
      setProblems({});
    }) as Dispatch<SetStateAction<NewPlace>>,
    /** Says what a refusal means, or nothing when it is not about the place. */
    explain({ code, fields = {} }: Refusal): string {
      if (fields.host_key) {
        setHostKey({ line: fields.host_key, fingerprint: fields.fingerprint ?? "", changed: fields.place === "host_key_changed", accepted: false });
        return fields.place === "host_key_changed" ? placeTrouble("host_key_changed") : "The other server answers. Look first whether it is the right one.";
      }
      if (fields.place) {
        return placeTrouble(fields.place, fields.detail, place);
      }
      const invalid = fieldProblems(fields);
      setProblems(invalid);
      return code === "validation_error" && Object.keys(invalid).length > 0 ? "Look at the marked field." : "";
    },
  };
}

type PlaceState = ReturnType<typeof usePlace>;

/** What the helper on the server says about the password that the console accepts. */
function explainPassword({ code, fields }: Refusal): string {
  return code === "reauth_required" && fields?.password === "older"
    ? `This is your password, but the helper for the copies still has an older one. This command on the server gives it the new one: ${copiesPassword}`
    : "";
}

/** The four or five things that say where the copies go. */
function PlaceFields({ state, submitting, csrf }: { state: PlaceState; submitting: boolean; csrf: string }) {
  const id = useId();
  const [shown, setShown] = useState(false);
  const { place, saved, problems, hostKey, setHostKey, change } = state;
  const kept = isSameDoor(place, saved);
  /** The secret from before goes to no other door, so it has to be typed again. */
  const again = !kept && saved?.kind === place.kind && (place.kind === "s3" || place.sign_in === saved.sign_in);
  const set = (part: Partial<NewPlace>) => change((now) => ({ ...now, ...part }));
  const field = (name: "address" | "bucket" | "region" | "folder" | "key_id" | "user", label: string, hint = "") => (
    <NameField
      label={label}
      name={name}
      value={place[name]}
      hint={hint}
      problem={problems[name]}
      readOnly={submitting}
      onChange={(value) => set({ [name]: value })}
    />
  );
  /** What the other server showed belongs to its address. */
  const address = (hint: string) => (
    <NameField
      label="Address"
      name="address"
      value={place.address}
      hint={hint}
      problem={problems.address}
      readOnly={submitting}
      onChange={(value) => {
        setHostKey(null);
        set({ address: value, host_key: saved && value.trim().toLowerCase() === saved.address ? saved.host_key : "" });
      }}
    />
  );
  const secret = (label: string, hint: string) => (
    <>
      <label htmlFor={`${id}-secret`}>{label}</label>
      <PasswordInput
        id={`${id}-secret`}
        name="place_secret"
        autoComplete="off"
        shown={shown}
        onShownChange={setShown}
        value={place.secret}
        readOnly={submitting}
        aria-invalid={problems.secret ? true : undefined}
        aria-describedby={problems.secret || hint ? `${id}-secret-hint` : undefined}
        onChange={(event) => set({ secret: event.target.value })}
      />
      {problems.secret || hint ? (
        <p id={`${id}-secret-hint`} className={problems.secret ? "field-problem" : "field-hint"} role={problems.secret ? "alert" : undefined}>
          {problems.secret || hint}
        </p>
      ) : null}
    </>
  );
  function choose(kind: PlaceKind) {
    setHostKey(null);
    change(formOf(saved?.kind === kind ? saved : null));
    set({ kind });
  }
  return (
    <>
      <fieldset className="choice-list" disabled={submitting}>
        <legend className="visually-hidden">Where the copies go</legend>
        <Choice
          name={`${id}-kind`}
          value="s3"
          title="Storage with S3"
          about="Amazon, Hetzner, Cloudflare, Backblaze and many more"
          checked={place.kind === "s3"}
          onChange={() => choose("s3")}
        />
        <Choice
          name={`${id}-kind`}
          value="sftp"
          title="Server with SFTP"
          about="Another server of yours, or a storage box"
          checked={place.kind === "sftp"}
          onChange={() => choose("sftp")}
        />
      </fieldset>
      {place.kind === "s3" ? (
        <div className="field-stack">
          {address("Your provider calls it endpoint, such as s3.eu-central-1.amazonaws.com.")}
          {field("bucket", "Bucket")}
          {field("region", "Region", "Leave it empty if your provider names none.")}
          {field("folder", "Folder in the bucket", "It can stay empty.")}
          {field(
            "key_id",
            "Access key ID",
            kept ? "Leave both empty to keep the key from before." : again ? "This is another place, so enter both halves of the key once more." : "",
          )}
          {secret("Secret access key", "")}
        </div>
      ) : (
        <>
          <div className="field-stack">
            {address("With a port when it is not 22, such as backup.example.com:23.")}
            {field("user", "User")}
            {field("folder", "Folder on that server", "Redgres makes it when it is not there. Empty means the folder of that user.")}
          </div>
          <fieldset className="segmented backup-switch" disabled={submitting}>
            <legend className="visually-hidden">How Redgres signs in there</legend>
            {(["key", "password"] as const).map((way) => (
              <label key={way}>
                <input type="radio" name={`${id}-sign-in`} checked={place.sign_in === way} onChange={() => set({ sign_in: way, secret: "" })} />
                {way === "key" ? "With a key" : "With a password"}
              </label>
            ))}
          </fieldset>
          {place.sign_in === "key" ? (
            <PublicKey csrf={csrf} />
          ) : (
            <div className="field-stack">
              {secret(
                "Password of that user",
                kept ? "Leave it empty to keep the one from before." : again ? "This is another place or another key, so type the password once more." : "",
              )}
            </div>
          )}
          {hostKey ? (
            <HostKeyQuestion
              key={hostKey.line}
              hostKey={hostKey}
              submitting={submitting}
              onAnswer={(accepted) => {
                setHostKey({ ...hostKey, accepted });
                set({ host_key: accepted ? hostKey.line : (saved?.host_key ?? "") });
              }}
            />
          ) : null}
        </>
      )}
    </>
  );
}

/** Whether it is the right server. The question comes below everything else, so it asks for the focus. */
function HostKeyQuestion({ hostKey, submitting, onAnswer }: { hostKey: HostKey; submitting: boolean; onAnswer: (accepted: boolean) => void }) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    box.current?.querySelector("input")?.focus({ preventScroll: true });
    box.current?.scrollIntoView?.({ block: "nearest" });
  }, []);
  return (
    <div ref={box} className={hostKey.changed ? "backup-refusal" : "copies-host-key"}>
      <p>
        {hostKey.changed ? "The key that it shows now:" : "The other server shows this key:"}{" "}
        <span className="identifier">{displayText(hostKey.fingerprint)}</span>
      </p>
      <Tick checked={hostKey.accepted} disabled={submitting} onChange={onAnswer}>
        I compared it, and this is my server
      </Tick>
      <p className="field-hint">The provider of a storage box shows it on its page. If the other server is your own, this command shows it there:</p>
      <CopyCommand text={hostKeyCommand(hostKey.line)} label="Copy the command" />
      <p className="field-hint">Redgres sends nothing to a server with another key.</p>
    </div>
  );
}

/** The half of the key that the other server has to know. The server makes it the first time. */
function PublicKey({ csrf }: { csrf: string }) {
  const [asked, setAsked] = useState(0);
  const [answer, setAnswer] = useState<{ key?: string; error?: string }>({});
  useEffect(() => {
    let over = false;
    setAnswer({});
    void copiesKey(csrf)
      .catch(() => null)
      .then((result) => {
        if (!over) {
          setAnswer(result?.body.key ? { key: result.body.key } : { error: errorMessage(result?.body ?? {}, "The server did not answer.") });
        }
      });
    return () => {
      over = true;
    };
  }, [csrf, asked]);
  if (answer.error) {
    return (
      <p className="field-problem" role="alert">
        {answer.error}{" "}
        <button type="button" className="link-button" onClick={() => setAsked((count) => count + 1)}>
          Try again
        </button>
      </p>
    );
  }
  return (
    <div className="copies-key">
      <p>Add this key for that user, at your provider or in the file ~/.ssh/authorized_keys on that server:</p>
      {answer.key ? (
        <CopyCommand text={answer.key} label="Copy the key" />
      ) : (
        <p className="field-hint" role="status">
          The key is being made.
        </p>
      )}
    </div>
  );
}

/** What locks the copies and how long they stay. */
type Rest = { password: string; again: string; saved: boolean; keepDays: number; afterOwn: boolean };

function restOf(copies: Copies): Rest {
  return { password: "", again: "", saved: false, keepDays: copies.on ? copies.keep_days : usualDays, afterOwn: copies.after_own };
}

function isRestComplete({ password, again, saved }: Rest, on: boolean): boolean {
  return on && password === "" && again === "" ? true : isFilePassword(password) && again === password && saved;
}

function RestFields({ value, on, submitting, onChange }: { value: Rest; on: boolean; submitting: boolean; onChange: (value: Rest) => void }) {
  const id = useId();
  const { password, again, saved, keepDays, afterOwn } = value;
  const set = (part: Partial<Rest>) => onChange({ ...value, ...part });
  /** Of another number than those offered. It stays in the list, whose places Safari counts. */
  const [first] = useState(keepDays);
  const fresh = !on || password !== "";
  return (
    <>
      <FilePassword
        fresh
        first
        label={on ? "New password for the copies" : "Password for the copies"}
        hint={on ? "Leave it empty to keep the one from before." : `At least ${shortest} characters. It locks every copy, and nobody sees it here again.`}
        value={password}
        submitting={submitting}
        onChange={(next) => set({ password: next, saved: false })}
      />
      {fresh ? (
        <>
          <FilePassword
            label="The same once more"
            wrong={again !== "" && !password.startsWith(again) ? "The two are not the same." : ""}
            value={again}
            submitting={submitting}
            onChange={(next) => set({ again: next })}
          />
          <div className="form-warning">
            <p>Without this password every copy is worthless, for you, too. Keep it where you still find it when this server is gone.</p>
            <Tick checked={saved} disabled={submitting} onChange={(next) => set({ saved: next })}>
              I have saved it somewhere else
            </Tick>
          </div>
          {on ? <p className="field-hint">What is there already opens with the password from before.</p> : null}
        </>
      ) : null}
      <div className="field-stack">
        <label htmlFor={`${id}-keep`}>Keep copies there for</label>
        <select
          id={`${id}-keep`}
          value={keepDays}
          disabled={submitting}
          aria-describedby={`${id}-kept`}
          onChange={(event) => set({ keepDays: Number(event.target.value) })}
        >
          {[...new Set([...keepChoices, ...(first > 0 ? [first] : [])])]
            .sort((a, b) => a - b)
            .map((one) => (
              <option key={one} value={one}>
                {countOf(one, "day")}
              </option>
            ))}
          <option value={0}>Always, delete nothing</option>
        </select>
        <p id={`${id}-kept`} className="field-hint" role="status">
          {keepDays === 0
            ? "The key then needs no right to delete."
            : "After two days only the newest of each day stays. Days without a copy do not count. Redgres deletes only copies of this server."}
        </p>
      </div>
      <Tick checked={afterOwn} disabled={submitting} onChange={(next) => set({ afterOwn: next })}>
        Also send the backups that I make by hand
      </Tick>
    </>
  );
}

function Tick({ checked, disabled, onChange, children }: { checked: boolean; disabled: boolean; onChange: (checked: boolean) => void; children: ReactNode }) {
  return (
    <label className="care-agree">
      <input type="checkbox" checked={checked} aria-disabled={disabled || undefined} onChange={(event) => disabled || onChange(event.target.checked)} />
      {children}
    </label>
  );
}

/** The two steps to the first copy: a place that works, and then the password that locks the copies. */
export function StartCopiesDialog({
  copies,
  outside,
  csrf,
  go,
  onSaved,
  ...rest
}: DialogProps & { copies: Copies; outside: readonly string[]; onSaved: (copies: Copies) => void }) {
  const state = usePlace(null);
  const [isTested, setIsTested] = useState(false);
  /** It may not delete there. */
  const [mayOnlyAdd, setMayOnlyAdd] = useState(false);
  const [values, setValues] = useState(() => restOf(copies));
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");
  const open = isPrivateConnection();
  const choice = { place: state.place, file_password: values.password, keep_days: values.keepDays, after_own: values.afterOwn };

  async function test() {
    setSubmitting(true);
    setError("");
    // With 0 days the server does not mind a key that may not delete, and nobody would hear of it.
    let result = await testPlace({ ...choice, keep_days: values.keepDays || usualDays }, csrf).catch(() => null);
    const onlyAdds = addsOnly.has(result?.body.error?.fields?.place ?? "");
    setMayOnlyAdd(onlyAdds);
    if (onlyAdds) {
      // Good enough for copies that all stay, and many a key can do no more on purpose.
      setValues({ ...values, keepDays: 0 });
      result = await testPlace({ ...choice, keep_days: 0 }, csrf).catch(() => null);
    } else if (mayOnlyAdd && values.keepDays === 0) {
      setValues({ ...values, keepDays: usualDays }); // that was for the key from before
    }
    setSubmitting(false);
    if (result?.status === 200) {
      setIsTested(true);
      return;
    }
    setError(
      (result?.body.error && state.explain(result.body.error)) ||
        errorMessage(result?.body ?? {}, "The server did not answer, so nobody knows whether it works."),
    );
  }

  if (!isTested) {
    return (
      <Dialog
        title={title}
        intro="Each backup goes there as one file, locked with a password. First the place:"
        confirmLabel={open ? "Test" : undefined}
        cancelLabel={open ? "Cancel" : "Close"}
        incomplete={!state.isComplete}
        submitting={submitting}
        error={error}
        unsaved={state.place.secret ? lost : ""}
        returnFocusRef={rest.returnFocusRef}
        onCancel={rest.onCancel}
        onConfirm={() => void test()}
      >
        {outside.length > 0 ? (
          <p>
            <BroughtIn names={outside} lacking="The copies are" go={go} />
          </p>
        ) : null}
        {open ? <PlaceFields state={state} submitting={submitting} csrf={csrf} /> : <NotEncrypted go={go} />}
        {submitting ? (
          <p className="field-hint" role="status">
            Redgres writes a small file there, reads it and deletes it. That can take a minute.
          </p>
        ) : null}
      </Dialog>
    );
  }
  return (
    <BackupDialog<CopiesAnswer>
      {...rest}
      title={title}
      intro={
        <>
          The test worked: Redgres can write{mayOnlyAdd ? " and read" : ", read and delete"} at <Said text={placePhrase(state.place)} />.
          {mayOnlyAdd ? " It may not delete there, so every copy stays." : ""}{" "}
          <button type="button" className="link-button" onClick={() => setIsTested(false)}>
            Change the place
          </button>
        </>
      }
      confirm="Turn on"
      incomplete={!isRestComplete(values, false)}
      unsaved={lost}
      explain={(problem) => explainPassword(problem) || state.explain(problem)}
      send={(password) => saveCopies(choice, password, csrf)}
      onDone={(answer) => answer.copies && onSaved(answer.copies)}
    >
      {(sending) => <RestFields value={values} on={false} submitting={sending} onChange={setValues} />}
    </BackupDialog>
  );
}

/** Another place, or a new key for the same one. The server tests it before it takes it. */
export function CopiesPlaceDialog({ copies, csrf, go, onSaved, ...rest }: DialogProps & { copies: Copies; onSaved: (copies: Copies) => void }) {
  const [saved] = useState(copies.place);
  const state = usePlace(saved);
  const open = isPrivateConnection();
  const { keep_days, after_own } = copies;
  return (
    <BackupDialog<CopiesAnswer>
      {...rest}
      title="Where the copies go"
      intro="Redgres tests the place before it saves this. Copies at a place from before stay there."
      confirm="Save"
      incomplete={!state.isComplete}
      refusal={open ? undefined : <NotEncrypted go={go} />}
      unsaved={state.place.secret ? lost : ""}
      explain={(problem) => explainPassword(problem) || state.explain(problem)}
      send={(password) => saveCopies({ place: state.place, file_password: "", keep_days, after_own }, password, csrf)}
      onDone={(answer) => answer.copies && onSaved(answer.copies)}
    >
      {(submitting) => (open ? <PlaceFields state={state} submitting={submitting} csrf={csrf} /> : null)}
    </BackupDialog>
  );
}

/** How long the copies stay, which backups go, and a new password. */
export function CopiesRestDialog({
  copies,
  csrf,
  go,
  onSaved,
  ...rest
}: DialogProps & { copies: Copies; onSaved: (copies: Copies, relocked: boolean) => void }) {
  const [values, setValues] = useState(() => restOf(copies));
  const [place] = useState(() => formOf(copies.place));
  const open = isPrivateConnection();
  const choice = { place, file_password: values.password, keep_days: values.keepDays, after_own: values.afterOwn };
  return (
    <BackupDialog<CopiesAnswer>
      {...rest}
      title="How the copies are kept"
      confirm="Save"
      incomplete={!isRestComplete(values, true)}
      refusal={open ? undefined : <NotEncrypted go={go} />}
      unsaved={values.password ? lost : ""}
      explain={(problem) => explainPassword(problem) || (problem.fields?.place ? placeTrouble(problem.fields.place, problem.fields.detail, copies.place) : "")}
      send={(password) => saveCopies(choice, password, csrf)}
      onDone={(answer) => answer.copies && onSaved(answer.copies, values.password !== "")}
    >
      {(submitting) => (open ? <RestFields value={values} on submitting={submitting} onChange={setValues} /> : null)}
    </BackupDialog>
  );
}

export function EndCopiesDialog({ csrf, go: _go, onSaved, ...rest }: DialogProps & { onSaved: (copies: Copies) => void }) {
  return (
    <BackupDialog<CopiesAnswer>
      {...rest}
      title="Send no more copies?"
      intro="Redgres forgets the place, its key and the password of the copies. The copies that are there stay, and still open only with that password."
      confirm="Turn off"
      passwordFirst
      explain={explainPassword}
      send={(password) => endCopies(password, csrf)}
      onDone={(answer) => answer.copies && onSaved(answer.copies)}
    />
  );
}
