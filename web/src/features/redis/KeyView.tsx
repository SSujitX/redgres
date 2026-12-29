import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { errorMessage, loadMessage, noAnswer, sessionExpired, type ApiErrorBody, type ApiResult } from "../../api/client";
import {
  changeKeyExpiry,
  changeKeyValue,
  deleteKeys,
  fetchKeyValue,
  type KeyChange,
  type KeyEntry,
  type KeyItem,
} from "../../api/redisKeys";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import PasswordField from "../../components/PasswordField";
import { showOpened } from "../../components/showOpened";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";
import { formatTtl } from "../../text/formatTtl";
import ChangeBar from "../data/ChangeBar";
import DataGrid, { type GridColumn, type GridRow } from "../data/DataGrid";
import { editHint } from "../data/editHint";
import ReviewDialog, { type ReviewItem } from "../data/ReviewDialog";
import UnsavedQuestion from "../data/UnsavedQuestion";
import ValueField from "../data/ValueField";
import type { ChangePermissions } from "../data/useChangeSwitches";
import { holdsText, typeName } from "./keyText";
import { cannotBeUndone } from "../../text/cannotBeUndone";

const changesPerSave = 100;
/** A save carries the old and the new text, and the server takes 64 KB. */
const textLimit = 28 * 1024;

/** One change that waits for the review. `name` is the field, index, member or stream ID. */
type Waiting = {
  kind: "change" | "add" | "remove";
  from: string | null;
  to: string | null;
  /** `from` is not the whole value, so the server cannot compare it. */
  partial?: boolean;
};

/** Bytes that are not text come as an escaped form, which does not name the entry. */
function nameable(type: string, entry: KeyEntry): boolean {
  if (entry.printable) {
    return true;
  }
  return type !== "set" && entry.field !== null && !/^".*\\.*"$/s.test(entry.field);
}

/** What an entry of each type is called, and which parts of it can be changed. */
const shapes: Record<string, { name: string; value: string | null; one: string; edits: boolean; adds: boolean; removes: boolean }> = {
  hash: { name: "Field", value: "Value", one: "field", edits: true, adds: true, removes: true },
  list: { name: "Position", value: "Value", one: "item", edits: true, adds: false, removes: false },
  set: { name: "Member", value: null, one: "member", edits: false, adds: true, removes: true },
  zset: { name: "Member", value: "Score", one: "member", edits: true, adds: true, removes: true },
  stream: { name: "ID", value: "Fields", one: "entry", edits: false, adds: false, removes: true },
};

const textName = "value";
const missing = "this value cannot be shown";
const gone = "This key no longer exists. It was deleted or it expired.";

type Ask = { kind: "review" } | { kind: "delete" } | { kind: "expiry" } | { kind: "add" } | { kind: "entry"; name: string };

/** One key and everything in it. */
export default function KeyView({
  csrf,
  item,
  refreshKey,
  permissions,
  onChanged,
  onGone,
}: {
  csrf: string;
  item: KeyItem;
  /** Grows when the page is refreshed. */
  refreshKey: number;
  permissions: ChangePermissions;
  onChanged: () => void;
  onGone: () => void;
}) {
  const [key, setKey] = useState(item);
  const [text, setText] = useState<string | null>(null);
  /** Why the text cannot be changed here. Empty when it can. */
  const [textFixed, setTextFixed] = useState("");
  const [entries, setEntries] = useState<KeyEntry[] | null>(null);
  const [cursor, setCursor] = useState("");
  const [loading, setLoading] = useState(true);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [waiting, setWaiting] = useState<ReadonlyMap<string, Waiting>>(new Map());
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [ask, setAsk] = useState<Ask | null>(null);
  const [password, setPassword] = useState("");
  const [askError, setAskError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [note, setNote] = useState("");
  const loadAbort = useRef<AbortController | null>(null);
  /** From where the last answer was asked for. */
  const asked = useRef("");
  const regionRef = useRef<HTMLElement | null>(null);
  const reviewRef = useRef<HTMLButtonElement | null>(null);
  const openerRef = useRef<HTMLElement | null>(null);

  const shape = shapes[key.type];
  /** So the sheet has about its height before the value is here. A text has no rows. */
  const expected = item.type === "string" ? 3 : Math.min(Math.max(item.length ?? 6, 1), 50);
  const editState = permissions.state("redis_key_edit");
  const mayEdit = editState === "on" || editState === "unknown";

  async function load(at: string) {
    loadAbort.current?.abort();
    const controller = new AbortController();
    loadAbort.current = controller;
    asked.current = at;
    setLoading(true);
    setError("");
    try {
      const result = await fetchKeyValue(item.id, at, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && result.body.key) {
        const next = result.body.entries ?? [];
        setKey(result.body.key);
        setText(result.body.text ?? null);
        setTextFixed(
          result.body.printable === false
            ? "This value is not plain text, so it cannot be changed here."
            : result.body.cut === true
              ? "This value is longer than 256 KB. Only its start is shown, so it cannot be changed here."
              : new Blob([result.body.text ?? ""]).size > textLimit
                ? "This value is longer than 28 KB, which is the most that can be changed here."
                : "",
        );
        setEntries((current) => (at === "" ? next : [...(current ?? []), ...next]));
        setCursor(result.body.cursor ?? "");
        setLoaded(true);
      } else {
        setError(result.status === 404 ? gone : loadMessage(result, missing));
      }
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      setError(loadMessage(null, missing));
    }
    setLoading(false);
  }

  useEffect(() => {
    void load("");
    return () => loadAbort.current?.abort();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- a key has a view of its own
  }, [refreshKey]);

  useEffect(() => {
    const region = regionRef.current;
    region?.focus({ preventScroll: true });
    if (region) {
      showOpened(region);
    }
  }, []);

  function nameOf(entry: KeyEntry): string {
    return entry.field ?? entry.value;
  }

  function wait(name: string, change: Waiting | null) {
    if (change && !waiting.has(name) && waiting.size >= changesPerSave) {
      setNote(`One save takes up to ${changesPerSave} changes. Save or discard these first.`);
      return;
    }
    setNote("");
    setWaiting((current) => {
      const next = new Map(current);
      if (change === null) {
        next.delete(name);
      } else {
        next.set(name, change);
      }
      return next;
    });
  }

  function changeEntry(name: string, value: string) {
    const before = waiting.get(name);
    if (before?.kind === "add") {
      wait(name, { ...before, to: value });
      return;
    }
    const stored = entries?.find((entry) => nameOf(entry) === name)?.value ?? null;
    wait(name, stored === value ? null : { kind: "change", from: stored, to: value });
  }

  function removeChosen() {
    setNote("");
    setWaiting((current) => {
      const next = new Map(current);
      for (const name of chosen) {
        if (next.get(name)?.kind === "add") {
          next.delete(name);
        } else if (next.has(name) || next.size < changesPerSave) {
          const entry = entries?.find((candidate) => nameOf(candidate) === name);
          next.set(name, {
            kind: "remove",
            from: entry?.value ?? null,
            to: null,
            partial: entry?.cut === true || entry?.printable === false,
          });
        }
      }
      return next;
    });
    setChosen(new Set());
    regionRef.current?.focus({ preventScroll: true });
  }

  function open(next: Ask, opener: HTMLElement | null) {
    openerRef.current = opener;
    setPassword("");
    setAskError("");
    setAsk(next);
  }

  function close() {
    setAsk(null);
    setPassword("");
    setAskError("");
    setSubmitting(false);
  }

  async function send(request: Promise<ApiResult<ApiErrorBody>>, onDone: () => void, fallback: string) {
    setSubmitting(true);
    setAskError("");
    try {
      const result = await request;
      if (result.status === 200) {
        onDone();
        return;
      }
      if (result.body.error?.code === "reauth_required") {
        setPassword("");
        setAskError(wrongOwnerPassword);
      } else {
        setAskError(result.status === 401 ? sessionExpired : errorMessage(result.body, fallback));
      }
    } catch {
      setAskError(noAnswer);
    }
    setSubmitting(false);
  }

  function done(message: string) {
    openerRef.current = regionRef.current;
    close();
    setWaiting(new Map());
    setChosen(new Set());
    setNote(message);
    onChanged();
    void load("");
  }

  function save() {
    const changes = Array.from(waiting, ([name, change]): KeyChange => {
      const expected = change.from === null || change.partial ? {} : { expected: change.from };
      if (key.type === "string") {
        return { op: "set", value: change.to ?? "", ...expected };
      }
      if (change.kind === "remove") {
        return { op: "remove", field: name, ...(key.type === "set" || key.type === "stream" ? {} : expected) };
      }
      return key.type === "set"
        ? { op: "set", field: name, value: "" }
        : { op: "set", field: name, value: change.to ?? "", ...expected };
    });
    void send(
      changeKeyValue(key.id, key.type, changes, password, csrf),
      () => done(`${countOf(changes.length, "change")} saved.`),
      "The changes could not be saved. Nothing was changed.",
    );
  }

  const columns = useMemo<GridColumn[]>(() => {
    if (!shape) {
      return [];
    }
    const scores = key.type === "zset";
    const name: GridColumn = {
      id: "name",
      label: shape.name,
      wide: shape.value === null,
      fill: scores ? 100 : undefined,
      numeric: key.type === "list",
    };
    return shape.value === null
      ? [name]
      : [
          name,
          {
            id: "value",
            label: shape.value,
            fill: scores ? undefined : 100,
            editable: shape.edits,
            emptyText: true,
            numeric: scores,
          },
        ];
  }, [shape, key.type]);

  const rows = useMemo<GridRow[]>(() => {
    const added = Array.from(waiting)
      .filter(([, change]) => change.kind === "add")
      .map(([name, change]) => ({
        id: name,
        label: name,
        added: true,
        cells: [{ value: name }, { value: change.to }].slice(0, columns.length),
      }));
    const stored = (entries ?? []).map((entry) => {
      const name = nameOf(entry);
      return {
        id: name,
        label: name,
        removed: waiting.get(name)?.kind === "remove",
        fixed: !nameable(key.type, entry),
        // Bytes that are not text can be read here, but not typed back.
        cells: [{ value: name }, { value: entry.value, cut: entry.cut || !entry.printable }].slice(0, columns.length),
      };
    });
    return [...added, ...stored];
  }, [entries, waiting, columns.length, key.type]);

  const drafts = useMemo(
    () =>
      new Map(
        Array.from(waiting)
          .filter(([, change]) => change.kind === "change")
          .map(([name, change]) => [name, new Map([["value", change.to]])]),
      ),
    [waiting],
  );

  const reviewItems = Array.from(
    waiting,
    ([name, change]): ReviewItem => ({
      key: name,
      name,
      kind: change.kind,
      from: change.from,
      to: change.kind === "add" && shape?.value === null ? name : change.to,
    }),
  );
  const openEntry = ask?.kind === "entry" ? entries?.find((entry) => nameOf(entry) === ask.name) : undefined;
  const draftText = waiting.get(textName);

  return (
    <section
      ref={regionRef}
      className="sheet key-view"
      tabIndex={-1}
      aria-label={`Key ${displayText(item.name)}`}
      aria-busy={loading}
    >
      <UnsavedQuestion count={waiting.size} onDiscard={() => setWaiting(new Map())} />
      <header className="sheet-head">
        <div className="sheet-title key-title">
          <h2 className="identifier">{displayText(key.name)}</h2>
          <p className="muted-copy meta-line">
            <span>{typeName(key.type)}</span>
            {key.length === null ? null : <span>{holdsText(key)}</span>}
            {key.size_bytes === null ? null : <span>{formatBytes(key.size_bytes)} in memory</span>}
            <span>{key.ttl_ms === null ? "never expires" : `expires in ${formatTtl(key.ttl_ms)}`}</span>
          </p>
        </div>
        <div className="form-actions">
          {chosen.size > 0 && shape?.removes ? (
            <Permitted permissions={permissions} kind="redis_key_edit" danger onClick={removeChosen}>
              Remove {countOf(chosen.size, shape.one, shape.one === "entry" ? "entries" : undefined)}
            </Permitted>
          ) : (
            <Permitted
              permissions={permissions}
              kind="redis_key_delete"
              danger
              disabled={!loaded}
              onClick={(opener) => open({ kind: "delete" }, opener)}
            >
              <Icon name="trash" size={16} />
              Delete key
            </Permitted>
          )}
          <Permitted
            permissions={permissions}
            kind="redis_key_edit"
            disabled={!loaded}
            onClick={(opener) => open({ kind: "expiry" }, opener)}
          >
            Change expiry
          </Permitted>
          {shape?.adds ? (
            <Permitted
              permissions={permissions}
              kind="redis_key_edit"
              disabled={!loaded}
              onClick={(opener) => open({ kind: "add" }, opener)}
            >
              <Icon name="add" size={16} />
              Add {shape.one}
            </Permitted>
          ) : null}
        </div>
      </header>
      {loading ? (
        <p className="visually-hidden" role="status">
          Loading the value.
        </p>
      ) : null}
      {error === gone ? (
        <p className="form-warning sheet-message" role="alert">
          {error}
        </p>
      ) : error ? (
        <LoadProblem text={error} onRetry={() => void load(asked.current)} />
      ) : null}
      {!loaded && !error ? (
        <div className="sheet-loading" aria-hidden="true">
          {Array.from({ length: expected }, (_, index) => (
            <span key={index} className="loading-line" />
          ))}
        </div>
      ) : null}
      {loaded && !error && key.type === "string" ? (
        <div className="key-text">
          <ValueField
            key={text}
            name={textName}
            label="Value"
            type="text"
            nullable={false}
            stored={text ?? ""}
            value={draftText?.to ?? undefined}
            readOnly={!mayEdit || textFixed !== ""}
            hint={textFixed}
            onChange={(value) =>
              wait(
                textName,
                value === undefined || value === null || value === text ? null : { kind: "change", from: text, to: value },
              )
            }
          />
        </div>
      ) : null}
      {loaded && !error && shape ? (
        rows.length > 0 ? (
          <DataGrid
            caption={`${shape.name}s of ${displayText(key.name)}`}
            ownLabels
            columns={columns}
            rows={rows}
            busy={loading}
            drafts={drafts}
            onEdit={mayEdit && shape.edits ? (row, _column, value) => changeEntry(row.id, value ?? "") : undefined}
            onOpen={
              shape.value === null
                ? undefined
                : (row, _column, opener) => {
                    if (!row.added) {
                      open({ kind: "entry", name: row.id }, opener);
                    }
                  }
            }
            chosen={shape.removes ? chosen : undefined}
            onChoose={shape.removes ? setChosen : undefined}
          />
        ) : (
          <p className="sheet-none muted-copy">Nothing is left in this key.</p>
        )
      ) : null}
      {loaded && !error && !shape && key.type !== "string" ? (
        <p className="sheet-none muted-copy">
          Redgres cannot show values of the type {displayText(key.type)}. Redis Insight can.
        </p>
      ) : null}
      {cursor !== "" && !error ? (
        <div className="key-more">
          <button
            type="button"
            className="text-button quiet-button"
            aria-disabled={loading || undefined}
            onClick={() => {
              if (!loading) {
                void load(cursor);
              }
            }}
          >
            Load more
          </button>
        </div>
      ) : null}
      {loaded && !error ? (
        <ChangeBar
          changes={waiting.size}
          permission={editState}
          hint={
            shape?.edits
              ? rows.length === 0
                ? ""
                : editHint("value")
              : shape?.removes
                ? `Select ${shape.one === "entry" ? "entries" : `${shape.one}s`} to remove them.`
                : ""
          }
          note={note}
          reviewRef={reviewRef}
          onAllow={(opener) => permissions.withPermission("redis_key_edit", opener, () => {})}
          onDiscard={() => {
            setWaiting(new Map());
            regionRef.current?.focus({ preventScroll: true });
            void load("");
          }}
          onReview={() => open({ kind: "review" }, reviewRef.current)}
        />
      ) : null}

      {ask?.kind === "review" ? (
        <ReviewDialog
          target={key.name}
          groups={[{ key: key.id, label: "", items: reviewItems }]}
          password={password}
          error={askError}
          submitting={submitting}
          returnFocusRef={openerRef}
          onPasswordChange={setPassword}
          onCancel={close}
          onConfirm={save}
        />
      ) : null}
      {ask?.kind === "add" && shape ? (
        <AddEntryDialog
          shape={shape}
          taken={(name) => waiting.has(name) || (entries ?? []).some((entry) => nameOf(entry) === name)}
          returnFocusRef={openerRef}
          onCancel={close}
          onAdd={(name, value) => {
            wait(name, { kind: "add", from: null, to: value });
            close();
          }}
        />
      ) : null}
      {ask?.kind === "entry" && openEntry ? (
        <EntryDialog
          name={nameOf(openEntry)}
          entry={openEntry}
          draft={waiting.get(ask.name)?.kind === "change" ? (waiting.get(ask.name)?.to ?? undefined) : undefined}
          editable={mayEdit && shape?.edits === true && waiting.get(ask.name)?.kind !== "remove"}
          returnFocusRef={openerRef}
          onCancel={close}
          onKeep={(value) => {
            changeEntry(ask.name, value);
            close();
          }}
        />
      ) : null}
      {ask?.kind === "delete" ? (
        <Dialog
          title="Delete this key?"
          intro={
            <>
              <span className="identifier">{displayText(key.name)}</span> and everything in it are gone. {cannotBeUndone}
            </>
          }
          confirmLabel="Delete key"
          danger
          incomplete={password === ""}
          submitting={submitting}
          error={askError}
          returnFocusRef={openerRef}
          onCancel={close}
          onConfirm={() =>
            void send(
              deleteKeys([key.id], password, csrf),
              () => {
                setWaiting(new Map());
                close();
                onGone();
              },
              "The key could not be deleted.",
            )
          }
        >
          <PasswordField value={password} submitting={submitting} onChange={setPassword} />
        </Dialog>
      ) : null}
      {ask?.kind === "expiry" ? (
        <ExpiryDialog
          name={key.name}
          ttl={key.ttl_ms}
          password={password}
          error={askError}
          submitting={submitting}
          returnFocusRef={openerRef}
          onPasswordChange={setPassword}
          onCancel={close}
          onConfirm={(seconds) =>
            void send(
              changeKeyExpiry(key.id, seconds, password, csrf),
              () => {
                close();
                setNote(seconds === null ? "This key no longer expires." : `This key now expires in ${formatTtl(seconds * 1000)}.`);
                onChanged();
                setKey((current) => ({ ...current, ttl_ms: seconds === null ? null : seconds * 1000 }));
              },
              "The expiry could not be changed.",
            )
          }
        />
      ) : null}
    </section>
  );
}

/** A button for a change that may first have to be allowed. */
function Permitted({
  permissions,
  kind,
  danger = false,
  disabled = false,
  onClick,
  children,
}: {
  permissions: ChangePermissions;
  kind: "redis_key_edit" | "redis_key_delete";
  danger?: boolean;
  disabled?: boolean;
  onClick: (opener: HTMLElement) => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className={danger ? "danger-button danger-button-quiet" : "text-button"}
      disabled={disabled || permissions.state(kind) === "server-off"}
      onClick={(event) => {
        const opener = event.currentTarget;
        permissions.withPermission(kind, opener, () => onClick(opener));
      }}
    >
      {children}
    </button>
  );
}

function AddEntryDialog({
  shape,
  taken,
  returnFocusRef,
  onCancel,
  onAdd,
}: {
  shape: (typeof shapes)[string];
  taken: (name: string) => boolean;
  returnFocusRef: { current: HTMLElement | null };
  onCancel: () => void;
  onAdd: (name: string, value: string) => void;
}) {
  const [name, setName] = useState<string | null | undefined>(undefined);
  const [value, setValue] = useState<string | null | undefined>(undefined);
  const score = shape.value === "Score";
  const problem = name && taken(name) ? `This ${shape.one} is already there. Change it in the list instead.` : "";
  const badScore = score && value !== undefined && value !== "" && !/^[+-]?(\d+\.?\d*|\.\d+)(e[+-]?\d+)?$|^[+-]?inf$/i.test(value ?? "");
  return (
    <Dialog
      title={`Add a ${shape.one}`}
      intro="It joins the changes that wait for your review."
      confirmLabel="Add"
      wide
      multiline
      incomplete={!name || problem !== "" || badScore || (score && !value)}
      submitting={false}
      unsaved={name || value ? `The new ${shape.one} would be lost.` : ""}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onAdd(name ?? "", value ?? "")}
    >
      <div className="value-fields dialog-scroll">
        <ValueField name="name" label={shape.name} type="" nullable={false} value={name} problem={problem} onChange={setName} />
        {shape.value === null ? null : (
          <ValueField
            name="value"
            label={shape.value}
            type={score ? "" : "text"}
            nullable={false}
            value={value}
            problem={badScore ? "Enter a number." : ""}
            onChange={setValue}
          />
        )}
      </div>
    </Dialog>
  );
}

/** A value with the room it needs. */
function EntryDialog({
  name,
  entry,
  draft,
  editable,
  returnFocusRef,
  onCancel,
  onKeep,
}: {
  name: string;
  entry: KeyEntry;
  draft: string | undefined;
  editable: boolean;
  returnFocusRef: { current: HTMLElement | null };
  onCancel: () => void;
  onKeep: (value: string) => void;
}) {
  const [value, setValue] = useState<string | null | undefined>(draft);
  const whole = !entry.cut && entry.printable;
  return (
    <Dialog
      title={name}
      cancelLabel={editable && whole ? "Cancel" : "Close"}
      confirmLabel={editable && whole ? "Keep change" : undefined}
      wide
      multiline
      incomplete={value === draft}
      submitting={false}
      unsaved={(value ?? entry.value) === (draft ?? entry.value) ? "" : "What you changed here would be lost."}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onKeep(value ?? entry.value)}
    >
      <div className="key-text dialog-scroll">
        <ValueField
          name="value"
          label="Value"
          type="text"
          nullable={false}
          stored={entry.value}
          value={value}
          readOnly={!editable || !whole}
          hint={
            !entry.printable
              ? "This value is not plain text, so it cannot be changed here."
              : entry.cut
                ? "This value is longer than 8 KB. Only its start is shown, so it cannot be changed here."
                : ""
          }
          onChange={setValue}
        />
      </div>
    </Dialog>
  );
}

const units = [
  { id: "seconds", seconds: 1 },
  { id: "minutes", seconds: 60 },
  { id: "hours", seconds: 3600 },
  { id: "days", seconds: 86_400 },
];

function ExpiryDialog({
  name,
  ttl,
  password,
  error,
  submitting,
  returnFocusRef,
  onPasswordChange,
  onCancel,
  onConfirm,
}: {
  name: string;
  ttl: number | null;
  password: string;
  error: string;
  submitting: boolean;
  returnFocusRef: { current: HTMLElement | null };
  onPasswordChange: (value: string) => void;
  onCancel: () => void;
  onConfirm: (seconds: number | null) => void;
}) {
  const [never, setNever] = useState(ttl === null);
  // Starts from what is set now, in the words of the sentence above it.
  const [start] = useState(() => {
    const now = units.filter((item) => (ttl ?? 0) >= item.seconds * 2000).pop() ?? units[0];
    return ttl === null ? { amount: "1", unit: "hours" } : { amount: String(Math.max(1, Math.floor(ttl / 1000 / now.seconds))), unit: now.id };
  });
  const [amount, setAmount] = useState(start.amount);
  const [unit, setUnit] = useState(start.unit);
  const seconds = Math.round(Number(amount) * (units.find((item) => item.id === unit)?.seconds ?? 1));
  const valid = /^\d+$/.test(amount.trim()) && seconds > 0 && seconds <= 10 * 365 * 86_400;

  function choose(event: FormEvent<HTMLInputElement>) {
    setNever(event.currentTarget.value === "never");
  }

  return (
    <Dialog
      title="Change the expiry"
      intro={
        <>
          <span className="identifier">{displayText(name)}</span>{" "}
          {ttl === null ? "never expires now." : `expires in ${formatTtl(ttl)} now.`} Redis deletes a key when its time is up.
        </>
      }
      confirmLabel="Change expiry"
      incomplete={password === "" || (!never && !valid)}
      submitting={submitting}
      error={error}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => onConfirm(never ? null : seconds)}
    >
      <fieldset className="expiry-choice field-stack" disabled={submitting}>
        <legend className="visually-hidden">When it expires</legend>
        <label>
          <input type="radio" name="expiry" value="after" checked={!never} onChange={choose} />
          <span>Expires in</span>
        </label>
        <span className="expiry-amount">
          <input
            aria-label="Amount"
            inputMode="numeric"
            autoComplete="off"
            value={amount}
            disabled={never}
            aria-invalid={!never && !valid ? true : undefined}
            onChange={(event) => setAmount(event.target.value)}
          />
          <select aria-label="Unit" value={unit} disabled={never} onChange={(event) => setUnit(event.target.value)}>
            {units.map((item) => (
              <option key={item.id} value={item.id}>
                {item.id}
              </option>
            ))}
          </select>
        </span>
        <label>
          <input type="radio" name="expiry" value="never" checked={never} onChange={choose} />
          <span>Never expires</span>
        </label>
      </fieldset>
      <PasswordField value={password} submitting={submitting} onChange={onPasswordChange} />
    </Dialog>
  );
}
