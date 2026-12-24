import { useEffect, useMemo, useRef, useState } from "react";
import { errorMessage } from "../../api/client";
import { deleteKeys, fetchKeys, keyTypes, type KeyItem } from "../../api/redisKeys";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import PasswordField from "../../components/PasswordField";
import { cannotBeUndone } from "../../text/cannotBeUndone";
import { displayText } from "../../text/displayText";
import { formatBytes } from "../../text/formatBytes";
import { countOf } from "../../text/formatCount";
import { formatTtl } from "../../text/formatTtl";
import DataGrid, { type GridColumn, type GridRow } from "../data/DataGrid";
import type { ChangePermissions } from "../data/useChangeSwitches";
import { holdsText, typeName } from "./keyText";

export const redisUnavailable = "Redis is unavailable.";
export const sessionExpired = "Your session has expired. Sign in again to continue.";

const pageSize = 50;
/** A page can come back short or empty while there is more, so ask again, but not for ever. */
const roundsPerLoad = 12;
const deleteLimit = 500;
const noDrafts = new Map<string, ReadonlyMap<string, string | null>>();

const facts: GridColumn[] = [
  { id: "type", label: "Type", words: true },
  { id: "holds", label: "Holds", numeric: true, words: true },
  { id: "memory", label: "Memory", numeric: true, words: true },
  { id: "expires", label: "Expires", words: true },
];
const columns: GridColumn[] = [{ id: "key", label: "Key", opens: true, fill: 100 }, ...facts];
/** Only text has a start to show. */
const columnsWithPreview: GridColumn[] = [
  { id: "key", label: "Key", opens: true, fill: 70 },
  ...facts,
  { id: "preview", label: "Starts with", fill: 30 },
];

/** The keys below one prefix. */
export default function KeyList({
  csrf,
  prefix,
  permissions,
  onOpen,
  onDeleted,
}: {
  csrf: string;
  prefix: string;
  permissions: ChangePermissions;
  onOpen: (key: KeyItem) => void;
  onDeleted: () => void;
}) {
  const [keys, setKeys] = useState<KeyItem[] | null>(null);
  const [cursor, setCursor] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [searchText, setSearchText] = useState("");
  const [search, setSearch] = useState("");
  const [type, setType] = useState("");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [deleting, setDeleting] = useState(false);
  const [password, setPassword] = useState("");
  const [deleteError, setDeleteError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [note, setNote] = useState("");
  const loadAbort = useRef<AbortController | null>(null);
  const regionRef = useRef<HTMLElement | null>(null);
  const openerRef = useRef<HTMLElement | null>(null);

  async function load(next: { q: string; type: string }, more: boolean) {
    loadAbort.current?.abort();
    const controller = new AbortController();
    loadAbort.current = controller;
    setLoading(true);
    setError("");
    if (!more) {
      setChosen(new Set());
      setNote("");
    }
    const found = new Map<string, KeyItem>(more ? (keys ?? []).map((key) => [key.id, key]) : []);
    const wanted = found.size + pageSize;
    let at = more ? cursor : "";
    try {
      for (let round = 0; round < roundsPerLoad; round += 1) {
        const result = await fetchKeys(
          { prefix, q: next.q, type: next.type, cursor: at, limit: pageSize },
          { signal: controller.signal },
        );
        if (controller.signal.aborted) {
          return;
        }
        if (result.status !== 200 || !Array.isArray(result.body.keys)) {
          setKeys(null);
          setError(result.status === 401 ? sessionExpired : errorMessage(result.body, redisUnavailable));
          setLoading(false);
          return;
        }
        for (const key of result.body.keys) {
          found.set(key.id, key);
        }
        at = result.body.cursor ?? "";
        if (at === "" || found.size >= wanted) {
          break;
        }
      }
      setKeys(Array.from(found.values()));
      setCursor(at);
    } catch {
      if (controller.signal.aborted) {
        return;
      }
      setKeys(null);
      setError(redisUnavailable);
    }
    setLoading(false);
  }

  useEffect(() => {
    void load({ q: "", type: "" }, false);
    return () => loadAbort.current?.abort();
  }, []);

  function applySearch(next: { q: string; type: string }) {
    setSearch(next.q);
    setType(next.type);
    void load(next, false);
  }

  function closeDialog() {
    setDeleting(false);
    setPassword("");
    setDeleteError("");
    setSubmitting(false);
  }

  async function confirmDelete() {
    const ids = Array.from(chosen);
    setSubmitting(true);
    setDeleteError("");
    try {
      const result = await deleteKeys(ids, password, csrf);
      if (result.status === 200) {
        openerRef.current = regionRef.current;
        closeDialog();
        const gone = new Set(ids);
        setKeys((current) => (current ?? []).filter((key) => !gone.has(key.id)));
        setChosen(new Set());
        setNote(`${countOf(result.body.deleted ?? ids.length, "key")} deleted.`);
        onDeleted();
        return;
      }
      if (result.body.error?.code === "reauth_required") {
        setPassword("");
        setDeleteError(wrongOwnerPassword);
      } else {
        setDeleteError(result.status === 401 ? sessionExpired : errorMessage(result.body, "The keys could not be deleted."));
      }
    } catch {
      setDeleteError(redisUnavailable);
    }
    setSubmitting(false);
  }

  const previews = (keys ?? []).some((key) => key.preview);
  const rows = useMemo<GridRow[]>(
    () =>
      (keys ?? []).map((key) => ({
        id: key.id,
        label: key.name,
        cells: [
          key.name.startsWith(prefix) && key.name.length > prefix.length
            ? { value: key.name.slice(prefix.length), lead: prefix }
            : { value: key.name },
          { value: typeName(key.type) },
          { value: holdsText(key) },
          { value: key.size_bytes === null ? "" : formatBytes(key.size_bytes) },
          key.ttl_ms === null ? { value: "never", quiet: true } : { value: `in ${formatTtl(key.ttl_ms)}` },
          ...(previews ? [{ value: key.preview ?? "" }] : []),
        ],
      })),
    [keys, prefix, previews],
  );
  const chosenKeys = (keys ?? []).filter((key) => chosen.has(key.id));
  const filtered = search !== "" || type !== "";
  const deleteState = permissions.state("redis_key_delete");

  return (
    <section ref={regionRef} className="sheet key-sheet" tabIndex={-1} aria-label="Keys" aria-busy={loading}>
      <div className="sheet-tools">
        <form
          className="sheet-search"
          role="search"
          onSubmit={(event) => {
            event.preventDefault();
            applySearch({ q: searchText.trim(), type });
          }}
        >
          <Icon name="search" size={16} />
          <input
            type="search"
            aria-label="Search keys"
            placeholder={prefix ? "Search in this group" : "Search keys"}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            maxLength={128}
            value={searchText}
            onChange={(event) => {
              setSearchText(event.target.value);
              if (event.target.value === "" && search !== "") {
                applySearch({ q: "", type });
              }
            }}
          />
          <select
            aria-label="Type"
            value={type}
            onChange={(event) => applySearch({ q: searchText.trim(), type: event.target.value })}
          >
            <option value="">of any type</option>
            {keyTypes.map((name) => (
              <option key={name} value={name}>
                {typeName(name)}
              </option>
            ))}
          </select>
          <button type="submit" className="text-button">
            Search
          </button>
        </form>
        {chosen.size > 0 ? (
          <button
            type="button"
            className="danger-button danger-button-quiet"
            disabled={deleteState === "server-off" || chosen.size > deleteLimit}
            onClick={(event) => {
              const opener = event.currentTarget;
              permissions.withPermission("redis_key_delete", opener, () => {
                openerRef.current = opener;
                setDeleting(true);
              });
            }}
          >
            <Icon name="trash" size={16} />
            Delete {countOf(chosen.size, "key")}
          </button>
        ) : null}
      </div>
      {loading ? (
        <p className="visually-hidden" role="status">
          Loading keys.
        </p>
      ) : null}
      {error ? (
        <p className="form-warning sheet-message" role="alert">
          {error}{" "}
          <button
            type="button"
            className="link-button"
            onClick={() => {
              regionRef.current?.focus({ preventScroll: true });
              void load({ q: search, type }, false);
            }}
          >
            Try again
          </button>
        </p>
      ) : keys === null ? (
        <div className="sheet-loading" aria-hidden="true">
          {Array.from({ length: 12 }, (_, index) => (
            <span key={index} className="loading-line" />
          ))}
        </div>
      ) : keys.length > 0 ? (
        <DataGrid
          caption="Keys"
          ownLabels
          columns={previews ? columnsWithPreview : columns}
          rows={rows}
          busy={loading}
          drafts={noDrafts}
          onOpen={(row) => {
            const key = keys.find((item) => item.id === row.id);
            if (key) {
              onOpen(key);
            }
          }}
          chosen={chosen}
          onChoose={setChosen}
        />
      ) : (
        <p className="sheet-none muted-copy" role="status">
          {filtered
            ? cursor === ""
              ? "No key matches."
              : "Nothing matches so far. There are more keys to search."
            : "There are no keys here."}
        </p>
      )}
      {keys !== null && !error ? (
        <div className={note || keys.length > 0 || cursor !== "" ? "change-bar" : "change-bar is-empty"}>
          <p role="status">{note || (keys.length > 0 ? `${countOf(keys.length, "key")} shown` : "")}</p>
          {cursor !== "" ? (
            <button
              type="button"
              className="text-button"
              aria-disabled={loading || undefined}
              onClick={() => {
                if (!loading) {
                  void load({ q: search, type }, true);
                }
              }}
            >
              {keys.length === 0 ? "Keep searching" : "Load more"}
            </button>
          ) : null}
        </div>
      ) : null}
      {deleting ? (
        <Dialog
          title={`Delete ${countOf(chosenKeys.length, "key")}?`}
          intro={`The keys and everything in them are gone. ${cannotBeUndone}`}
          confirmLabel={`Delete ${countOf(chosenKeys.length, "key")}`}
          danger
          incomplete={password === ""}
          submitting={submitting}
          error={deleteError}
          returnFocusRef={openerRef}
          onCancel={closeDialog}
          onConfirm={() => void confirmDelete()}
        >
          <ul className="key-names" aria-label="Keys to delete" tabIndex={0}>
            {chosenKeys.map((key) => (
              <li key={key.id} className="identifier">
                {displayText(key.name)}
              </li>
            ))}
          </ul>
          <PasswordField first value={password} submitting={submitting} onChange={setPassword} />
        </Dialog>
      ) : null}
    </section>
  );
}
