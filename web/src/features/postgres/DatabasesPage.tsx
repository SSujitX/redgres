import { useEffect, useRef, useState, type MouseEvent, type ReactNode, type RefObject } from "react";
import { fetchOperation } from "../../api/operations";
import {
  createPostgresDatabase,
  deletePostgresRows,
  dropPostgresDatabase,
  duplicatePostgresDatabase,
  errorMessage,
  fetchPostgresConnection,
  fetchPostgresDatabase,
  fetchPostgresDatabases,
  fetchPostgresPrimaryKey,
  fetchPostgresRows,
  fetchPostgresTables,
  revealPostgresConnection,
  rotatePostgresCredentials,
  truncatePostgresDatabase,
  type DatabaseDetails,
  type DatabaseListItem,
  type RowPage,
  type TableItem,
} from "../../api/postgres";
import CopyButton from "../../components/CopyButton";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Icon, { EngineMark } from "../../components/icons";
import NameText from "../../components/NameText";
import UrlText from "../../components/UrlText";
import { useInspectorFocus } from "../../components/useInspectorFocus";
import CredentialTicket, { type ShownCredential } from "../redis/CredentialTicket";
import CreateDatabaseForm from "./CreateDatabaseForm";
import DeleteSelectedRowsDialog from "./DeleteSelectedRowsDialog";
import DropDatabaseDialog from "./DropDatabaseDialog";
import DuplicateDatabaseForm from "./DuplicateDatabaseForm";
import RotatePasswordDialog from "./RotatePasswordDialog";
import TruncateProjectDataDialog from "./TruncateProjectDataDialog";
import { returnFocus } from "../../hooks/useFocusTrap";
import { displayText } from "../../text/displayText";
import { formatPostgresSize } from "../../text/formatBytes";
import { copyText, copyTextFromPromise } from "../../text/copyText";

const maxRowQueryRunes = 128;
const sessionExpired = "Your session has expired. Sign in again to continue.";
const postgresUnavailable = "PostgreSQL is unavailable.";
const copyBlocked = "The browser blocked the copy. Use the copy buttons below.";
const vaultOutOfSyncCopy =
  "The PostgreSQL password was changed but the vault could not be saved. Rotate again.";
const isolationRollbackCopy =
  "The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back.";

type ConnectionUrls = {
  savedCredentialStatus: string;
  maskedDirectUrl: string | null;
  maskedPooledUrl: string | null;
};

function presentUrl(value: unknown): string | null {
  return typeof value === "string" && value !== "" ? value : null;
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return null;
  }
  return value as Record<string, unknown>;
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? value : "";
}

function parsePostgresCredential(raw: unknown): ShownCredential | null {
  const record = asRecord(raw);
  if (!record) {
    return null;
  }
  const username = stringField(record, "username");
  const password = stringField(record, "password");
  if (username === "" || password === "") {
    return null;
  }
  const urls = asRecord(record.urls);
  const directUrl = urls ? stringField(urls, "direct") : "";
  const pooledUrl = urls ? stringField(urls, "pooled") : "";
  const shown: ShownCredential = { username, password };
  if (directUrl !== "") {
    shown.directUrl = directUrl;
  }
  if (pooledUrl !== "") {
    shown.pooledUrl = pooledUrl;
  }
  return shown;
}

function rotationEligible(details: DatabaseDetails | null): boolean {
  if (!details) {
    return false;
  }
  const owner = details.owner ?? "";
  if (owner === "") {
    return false;
  }
  return details.security?.owner_can_login === true && details.security?.owner_is_superuser === false;
}

type UrlKind = "direct" | "pooled";

type SelectedTable = {
  schema: string;
  name: string;
};

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function isOperationId(value: string): boolean {
  return /^[0-9a-f]{32}$/.test(value);
}

function delay(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal.aborted) {
      reject(new DOMException("The operation was aborted.", "AbortError"));
      return;
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    function onAbort() {
      window.clearTimeout(timer);
      reject(new DOMException("The operation was aborted.", "AbortError"));
    }
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

function queryRuneCount(value: string): number {
  return Array.from(value).length;
}

function pkScalar(value: unknown): string | number | boolean | null {
  if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") {
    return value;
  }
  return null;
}

function pkKey(value: string | number | boolean): string {
  return JSON.stringify(value);
}

type DatabasesPageProps = {
  csrf?: string;
  focusDatabase?: string | null;
  focusNonce?: number;
  openCreate?: boolean;
  onCreateIntentConsumed?: () => void;
};

export default function DatabasesPage({
  csrf = "",
  focusDatabase = null,
  focusNonce = 0,
  openCreate = false,
  onCreateIntentConsumed,
}: DatabasesPageProps) {
  const [items, setItems] = useState<DatabaseListItem[] | null>(null);
  const [truncated, setTruncated] = useState(false);
  const [listError, setListError] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [details, setDetails] = useState<DatabaseDetails | null>(null);
  const [detailsError, setDetailsError] = useState("");
  const [loadingDetails, setLoadingDetails] = useState(false);
  const [connection, setConnection] = useState<ConnectionUrls | null>(null);
  const [connectionError, setConnectionError] = useState("");
  const [loadingConnection, setLoadingConnection] = useState(false);
  const [ticket, setTicket] = useState<ShownCredential | null>(null);
  const [ticketRotateWarning, setTicketRotateWarning] = useState(false);
  const [revealing, setRevealing] = useState(false);
  const [revealError, setRevealError] = useState("");
  const [copying, setCopying] = useState(false);
  /** The URL that is in the clipboard now, so its button can say so. Never the value. */
  const [copiedUrl, setCopiedUrl] = useState<UrlKind | null>(null);
  const [rotateOpen, setRotateOpen] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [rotateError, setRotateError] = useState("");
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [duplicateOpen, setDuplicateOpen] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const [duplicateError, setDuplicateError] = useState("");
  const [duplicateProgress, setDuplicateProgress] = useState<{ id: string; status: string } | null>(null);
  const [pendingSelect, setPendingSelect] = useState<string | null>(null);
  const revealAbort = useRef<AbortController | null>(null);
  const rotateAbort = useRef<AbortController | null>(null);
  const duplicateAbort = useRef<AbortController | null>(null);
  const listAbort = useRef<AbortController | null>(null);
  const createOpened = useRef(false);
  const createButtonRef = useRef<HTMLButtonElement | null>(null);
  /** The control that opened the current dialog or ticket. */
  const openerRef = useRef<HTMLElement | null>(null);
  const returnFocusAfterTicket = useRef(false);
  const [tables, setTables] = useState<TableItem[] | null>(null);
  const [tablesError, setTablesError] = useState("");
  const [tablesTruncated, setTablesTruncated] = useState(false);
  const [loadingTables, setLoadingTables] = useState(false);
  const [selectedTable, setSelectedTable] = useState<SelectedTable | null>(null);
  const [rowPage, setRowPage] = useState<RowPage | null>(null);
  const [rowsError, setRowsError] = useState("");
  const [rowsQueryError, setRowsQueryError] = useState("");
  const [loadingRows, setLoadingRows] = useState(false);
  const [queryDraft, setQueryDraft] = useState("");
  const [appliedQuery, setAppliedQuery] = useState("");
  const [primaryKey, setPrimaryKey] = useState<string[]>([]);
  const [selectedPks, setSelectedPks] = useState<Map<string, string | number | boolean>>(() => new Map());
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteConfirmation, setDeleteConfirmation] = useState("");
  const [deletePassword, setDeletePassword] = useState("");
  const [deleteError, setDeleteError] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [truncateOpen, setTruncateOpen] = useState(false);
  const [truncateConfirmation, setTruncateConfirmation] = useState("");
  const [truncatePassword, setTruncatePassword] = useState("");
  const [truncateError, setTruncateError] = useState("");
  const [truncating, setTruncating] = useState(false);
  const [dropOpen, setDropOpen] = useState(false);
  const [dropConfirmation, setDropConfirmation] = useState("");
  const [dropPassword, setDropPassword] = useState("");
  const [dropError, setDropError] = useState("");
  const [dropping, setDropping] = useState(false);
  const selectionAbort = useRef<AbortController | null>(null);
  const rowsAbort = useRef<AbortController | null>(null);
  const deleteAbort = useRef<AbortController | null>(null);
  const truncateAbort = useRef<AbortController | null>(null);
  const dropAbort = useRef<AbortController | null>(null);
  const rowsRegionRef = useRef<HTMLElement | null>(null);
  const paneRef = useRef<HTMLDivElement | null>(null);
  const inspectorRef = useRef<HTMLElement | null>(null);
  const returnToRow = useInspectorFocus(selected, paneRef, inspectorRef);

  async function loadList(controller: AbortController) {
    try {
      const result = await fetchPostgresDatabases({ signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        clearTicket();
        setPendingSelect(null);
        setCreateOpen(false);
        setCreateError("");
        setItems(null);
        setListError(sessionExpired);
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.databases)) {
        setItems(result.body.databases);
        setTruncated(result.body.truncated === true);
        setListError("");
        return;
      }
      setItems(null);
      setListError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setItems(null);
      setListError(postgresUnavailable);
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    listAbort.current = controller;
    void loadList(controller);
    return () => {
      controller.abort();
      selectionAbort.current?.abort();
      rowsAbort.current?.abort();
      revealAbort.current?.abort();
      rotateAbort.current?.abort();
      duplicateAbort.current?.abort();
      deleteAbort.current?.abort();
      truncateAbort.current?.abort();
      dropAbort.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!openCreate) {
      createOpened.current = false;
      return;
    }
    if (createOpened.current) {
      return;
    }
    if (duplicating) {
      createOpened.current = true;
      onCreateIntentConsumed?.();
      return;
    }
    if (ticket !== null || listError !== "") {
      createOpened.current = true;
      onCreateIntentConsumed?.();
      return;
    }
    if (items !== null && listError === "" && ticket === null) {
      setCreateOpen(true);
      createOpened.current = true;
      onCreateIntentConsumed?.();
    }
  }, [openCreate, items, listError, ticket, duplicating, onCreateIntentConsumed]);

  useEffect(() => {
    if (!selectedTable) {
      return;
    }
    const node = rowsRegionRef.current;
    // The chosen name makes room for its rows, so focus goes with the reader.
    node?.focus({ preventScroll: true });
    if (node && typeof node.scrollIntoView === "function") {
      node.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  }, [selectedTable]);

  useEffect(() => {
    if (ticket === null && returnFocusAfterTicket.current) {
      returnFocusAfterTicket.current = false;
      returnFocus(openerRef.current ?? inspectorRef.current);
    }
  }, [ticket]);

  function clearDeleteSecrets() {
    setDeleteOpen(false);
    setDeleteConfirmation("");
    setDeletePassword("");
    setDeleteError("");
    setDeleting(false);
  }

  function clearTruncateSecrets() {
    setTruncateOpen(false);
    setTruncateConfirmation("");
    setTruncatePassword("");
    setTruncateError("");
    setTruncating(false);
  }

  function clearDropSecrets() {
    setDropOpen(false);
    setDropConfirmation("");
    setDropPassword("");
    setDropError("");
    setDropping(false);
  }

  function clearRowSelection() {
    setSelectedPks(new Map());
    clearDeleteSecrets();
  }

  function clearRowState() {
    setSelectedTable(null);
    setRowPage(null);
    setRowsError("");
    setRowsQueryError("");
    setQueryDraft("");
    setAppliedQuery("");
    setLoadingRows(false);
    setPrimaryKey([]);
    clearRowSelection();
  }

  function clearTicket() {
    setTicket(null);
    setTicketRotateWarning(false);
    setRevealError("");
    setRevealing(false);
    setCopying(false);
    setCopiedUrl(null);
    setRotateOpen(false);
    setRotateError("");
    setRotating(false);
    setDuplicateOpen(false);
    setDuplicateError("");
    setDuplicating(false);
    setDuplicateProgress(null);
  }

  function backToDatabases() {
    returnToRow(selected);
    clearSelection();
  }

  function clearSelection() {
    selectionAbort.current?.abort();
    rowsAbort.current?.abort();
    revealAbort.current?.abort();
    rotateAbort.current?.abort();
    duplicateAbort.current?.abort();
    deleteAbort.current?.abort();
    truncateAbort.current?.abort();
    setSelected(null);
    setDetails(null);
    setDetailsError("");
    setLoadingDetails(false);
    setConnection(null);
    setConnectionError("");
    setLoadingConnection(false);
    setTables(null);
    setTablesError("");
    setTablesTruncated(false);
    setLoadingTables(false);
    clearTicket();
    clearTruncateSecrets();
    clearRowState();
  }

  function openDetails(name: string) {
    selectionAbort.current?.abort();
    rowsAbort.current?.abort();
    revealAbort.current?.abort();
    rotateAbort.current?.abort();
    duplicateAbort.current?.abort();
    deleteAbort.current?.abort();
    truncateAbort.current?.abort();
    dropAbort.current?.abort();
    const controller = new AbortController();
    selectionAbort.current = controller;
    setSelected(name);
    setDetails(null);
    setDetailsError("");
    setLoadingDetails(true);
    setConnection(null);
    setConnectionError("");
    setLoadingConnection(true);
    setTables(null);
    setTablesError("");
    setTablesTruncated(false);
    setLoadingTables(true);
    setPendingSelect(null);
    clearTicket();
    clearTruncateSecrets();
    clearDropSecrets();
    clearRowState();
    void loadDetails(name, controller);
    void loadConnection(name, controller);
    void loadTables(name, controller);
  }

  useEffect(() => {
    if (!focusDatabase) {
      return;
    }
    openDetails(focusDatabase);
  }, [focusDatabase, focusNonce]);

  async function loadDetails(name: string, controller: AbortController) {
    try {
      const result = await fetchPostgresDatabase(name, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && result.body.database?.name === name) {
        setDetails(result.body.database);
        setDetailsError("");
        return;
      }
      setDetails(null);
      setDetailsError(errorMessage(result.body, "Database details are unavailable"));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDetails(null);
      setDetailsError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoadingDetails(false);
      }
    }
  }

  async function loadConnection(name: string, controller: AbortController) {
    try {
      const result = await fetchPostgresConnection(name, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        setConnection(null);
        setConnectionError(sessionExpired);
        return;
      }
      if (result.status === 200) {
        setConnection({
          savedCredentialStatus: result.body.saved_credential?.status ?? "",
          maskedDirectUrl: presentUrl(result.body.masked_direct_url),
          maskedPooledUrl: presentUrl(result.body.masked_pooled_url),
        });
        setConnectionError("");
        return;
      }
      setConnection(null);
      setConnectionError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setConnection(null);
      setConnectionError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoadingConnection(false);
      }
    }
  }

  /** The saved credential, or null after it has said why there is none. */
  async function revealCredential(name: string, controller: AbortController): Promise<ShownCredential | null> {
    const result = await revealPostgresConnection(name, csrf, { signal: controller.signal });
    if (controller.signal.aborted) {
      return null;
    }
    const shown = result.status === 200 ? parsePostgresCredential(result.body.credential) : null;
    if (!shown) {
      setRevealError(
        result.status === 401
          ? sessionExpired
          : errorMessage(result.body, result.status === 404 ? "Not found" : postgresUnavailable),
      );
    }
    return shown;
  }

  async function handleReveal() {
    if (!selected || revealing || rotating || creating || duplicating || truncating || dropping || ticket) {
      return;
    }
    revealAbort.current?.abort();
    const controller = new AbortController();
    revealAbort.current = controller;
    setCopying(false);
    setRevealing(true);
    setRevealError("");
    try {
      const shown = await revealCredential(selected, controller);
      if (shown) {
        setTicketRotateWarning(false);
        setTicket(shown);
      }
    } catch (err) {
      if (!controller.signal.aborted && !isAbortError(err)) {
        setRevealError(postgresUnavailable);
      }
    } finally {
      if (!controller.signal.aborted) {
        setRevealing(false);
      }
    }
  }

  /**
   * Copies the real URL where the reader is: the password goes to the clipboard
   * and nowhere else. The ticket opens only when the browser refuses the copy.
   */
  async function handleCopyUrl(kind: UrlKind) {
    if (!selected || copying || revealing || rotating || creating || duplicating || truncating || dropping) {
      return;
    }
    setCopiedUrl(null);
    setRevealError("");
    if (ticket) {
      const copied = await copyText((kind === "direct" ? ticket.directUrl : ticket.pooledUrl) ?? "");
      setCopiedUrl(copied ? kind : null);
      setRevealError(copied ? "" : copyBlocked);
      return;
    }
    revealAbort.current?.abort();
    const controller = new AbortController();
    revealAbort.current = controller;
    setCopying(true);
    let shown: ShownCredential | null = null;
    try {
      const copied = await copyTextFromPromise(async () => {
        shown = await revealCredential(selected, controller);
        const url = kind === "direct" ? shown?.directUrl : shown?.pooledUrl;
        if (!url) {
          throw new Error("no url to copy");
        }
        return url;
      });
      if (controller.signal.aborted) {
        return;
      }
      if (copied) {
        setCopiedUrl(kind);
      } else {
        setRevealError(copyBlocked);
        setTicketRotateWarning(false);
        setTicket(shown);
      }
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      // Without a credential the reason is already on the page, unless the request itself failed.
      if (shown) {
        setRevealError(postgresUnavailable);
      } else {
        setRevealError((reason) => reason || postgresUnavailable);
      }
    } finally {
      if (revealAbort.current === controller) {
        setCopying(false);
      }
    }
  }

  async function handleRotate(confirmation: string) {
    if (!selected || rotating || revealing || creating || duplicating || truncating || dropping || ticket) {
      return;
    }
    // A copy that is still running would put the old password in the clipboard.
    revealAbort.current?.abort();
    rotateAbort.current?.abort();
    const controller = new AbortController();
    rotateAbort.current = controller;
    setCopiedUrl(null);
    setRotating(true);
    setRotateError("");
    try {
      const result = await rotatePostgresCredentials(selected, confirmation, csrf, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        setRotateOpen(false);
        setRotateError("");
        setTicket(null);
        setTicketRotateWarning(false);
        setRevealError(sessionExpired);
        return;
      }
      if (result.status === 400 || result.status === 403) {
        setRotateError(
          errorMessage(
            result.body,
            result.status === 403
              ? "This PostgreSQL name is protected"
              : "Type the database name exactly to confirm rotation",
          ),
        );
        return;
      }
      if (result.status === 404) {
        setRotateOpen(false);
        setRotateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, "Not found"));
        return;
      }
      if (result.status === 503) {
        const copy = errorMessage(result.body, postgresUnavailable);
        if (copy === vaultOutOfSyncCopy) {
          setRotateError(vaultOutOfSyncCopy);
          return;
        }
        setRotateOpen(false);
        setRotateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 200) {
        const shown = parsePostgresCredential(result.body.credential);
        if (!shown) {
          setRotateError(errorMessage(result.body, postgresUnavailable));
          return;
        }
        setRotateOpen(false);
        setRotateError("");
        setTicketRotateWarning(true);
        setTicket(shown);
        return;
      }
      setRotateError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setRotateError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setRotating(false);
      }
    }
  }

  function refreshList() {
    listAbort.current?.abort();
    const controller = new AbortController();
    listAbort.current = controller;
    void loadList(controller);
  }

  function dismissTicket() {
    const name = pendingSelect;
    // A new database takes focus itself. Otherwise go back to what opened the ticket.
    returnFocusAfterTicket.current = name === null;
    clearTicket();
    setPendingSelect(null);
    if (name) {
      openDetails(name);
    }
  }

  async function handleCreate(database: string, owner: string) {
    if (ticket !== null || duplicating || truncating || dropping) {
      return;
    }
    setCreating(true);
    setCreateError("");
    try {
      const result = await createPostgresDatabase(database, owner, csrf);
      if (result.status === 401) {
        clearTicket();
        setPendingSelect(null);
        setCreateOpen(false);
        setCreateError("");
        setItems(null);
        setListError(sessionExpired);
        return;
      }
      if (result.status === 201) {
        const shown = parsePostgresCredential(result.body.credential);
        if (!shown) {
          setCreateError(errorMessage(result.body, postgresUnavailable));
          return;
        }
        const createdName =
          typeof result.body.resource?.name === "string" && result.body.resource.name !== ""
            ? result.body.resource.name
            : database;
        setCreateOpen(false);
        setCreateError("");
        setTicketRotateWarning(false);
        setTicket(shown);
        setPendingSelect(createdName);
        refreshList();
        return;
      }
      setCreateError(errorMessage(result.body, postgresUnavailable));
    } catch {
      setCreateError(postgresUnavailable);
    } finally {
      setCreating(false);
    }
  }

  function expireDuplicateSession() {
    setDuplicateOpen(false);
    setDuplicateError("");
    setDuplicateProgress(null);
    setTicket(null);
    setTicketRotateWarning(false);
    setRevealError(sessionExpired);
  }

  async function pollDuplicateOperation(
    operationId: string,
    submittedName: string,
    controller: AbortController,
  ): Promise<string | null> {
    let waitBeforePoll = false;
    while (!controller.signal.aborted) {
      if (waitBeforePoll) {
        await delay(1000, controller.signal);
      }
      waitBeforePoll = true;
      let result: Awaited<ReturnType<typeof fetchOperation>>;
      try {
        result = await fetchOperation(operationId, { signal: controller.signal });
      } catch (err) {
        if (controller.signal.aborted || isAbortError(err)) {
          return null;
        }
        setDuplicateProgress(null);
        setDuplicateError(postgresUnavailable);
        return null;
      }
      if (controller.signal.aborted) {
        return null;
      }
      if (result.status === 401) {
        expireDuplicateSession();
        return null;
      }
      if (result.status !== 200) {
        setDuplicateProgress(null);
        setDuplicateError(errorMessage(result.body, postgresUnavailable));
        return null;
      }
      const operation = asRecord(result.body.operation);
      const status = operation ? stringField(operation, "status") : "";
      setDuplicateProgress({ id: operationId, status });
      if (status === "succeeded") {
        const succeeded = operation ? asRecord(operation.result) : null;
        const named = succeeded ? stringField(succeeded, "database") : "";
        return named !== "" ? named : submittedName;
      }
      if (status === "failed" || status === "indeterminate" || status === "canceled") {
        const failed = operation ? asRecord(operation.error) : null;
        const message = failed ? stringField(failed, "message") : "";
        setDuplicateProgress(null);
        setDuplicateError(message !== "" ? message : postgresUnavailable);
        return null;
      }
    }
    return null;
  }

  async function handleDuplicate(database: string, owner: string) {
    if (!selected || duplicating || revealing || rotating || creating || truncating || dropping || ticket) {
      return;
    }
    duplicateAbort.current?.abort();
    const controller = new AbortController();
    duplicateAbort.current = controller;
    setDuplicating(true);
    setDuplicateError("");
    try {
      const result = await duplicatePostgresDatabase(selected, database, owner, csrf, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        expireDuplicateSession();
        return;
      }
      if (result.status === 400 || result.status === 403 || result.status === 409) {
        setDuplicateError(
          errorMessage(
            result.body,
            result.status === 403
              ? "This PostgreSQL name is protected"
              : result.status === 409
                ? "A PostgreSQL database with this name already exists"
                : "Invalid database name",
          ),
        );
        return;
      }
      if (result.status === 404) {
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, "Not found"));
        return;
      }
      if (result.status === 503) {
        const copy = errorMessage(result.body, postgresUnavailable);
        if (copy === isolationRollbackCopy) {
          setDuplicateError(isolationRollbackCopy);
          return;
        }
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 202) {
        const operation = asRecord(result.body.operation);
        const operationId = operation ? stringField(operation, "id") : "";
        if (!isOperationId(operationId)) {
          setDuplicateError(errorMessage(result.body, postgresUnavailable));
          return;
        }
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicket(null);
        setTicketRotateWarning(false);
        setDuplicateProgress({ id: operationId, status: operation ? stringField(operation, "status") : "" });
        const createdName = await pollDuplicateOperation(operationId, database, controller);
        if (controller.signal.aborted || createdName === null) {
          return;
        }
        setDuplicateProgress(null);
        setDuplicating(false);
        refreshList();
        openDetails(createdName);
        return;
      }
      if (result.status === 201) {
        const shown = parsePostgresCredential(result.body.credential);
        if (!shown) {
          setDuplicateError(errorMessage(result.body, postgresUnavailable));
          return;
        }
        const createdName =
          typeof result.body.resource?.name === "string" && result.body.resource.name !== ""
            ? result.body.resource.name
            : database;
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicketRotateWarning(false);
        setTicket(shown);
        setPendingSelect(createdName);
        refreshList();
        return;
      }
      setDuplicateError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDuplicateProgress(null);
      setDuplicateError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setDuplicating(false);
      }
    }
  }

  async function loadTables(name: string, controller: AbortController) {
    try {
      const result = await fetchPostgresTables(name, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.tables)) {
        setTables(result.body.tables);
        setTablesTruncated(result.body.truncated === true);
        setTablesError("");
        return;
      }
      setTables(null);
      setTablesTruncated(false);
      setTablesError(errorMessage(result.body, "Tables are unavailable"));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setTables(null);
      setTablesTruncated(false);
      setTablesError("Tables are unavailable.");
    } finally {
      if (!controller.signal.aborted) {
        setLoadingTables(false);
      }
    }
  }

  function openTable(table: SelectedTable) {
    if (!selected) {
      return;
    }
    rowsAbort.current?.abort();
    deleteAbort.current?.abort();
    const controller = new AbortController();
    rowsAbort.current = controller;
    setSelectedTable(table);
    setQueryDraft("");
    setAppliedQuery("");
    setRowsQueryError("");
    setRowPage(null);
    setRowsError("");
    setLoadingRows(true);
    setPrimaryKey([]);
    clearRowSelection();
    void loadRows(selected, table.schema, table.name, "", 0, controller);
  }

  function closeTable() {
    rowsAbort.current?.abort();
    deleteAbort.current?.abort();
    clearTruncateSecrets();
    clearDropSecrets();
    clearRowState();
  }

  function applySearch() {
    if (!selected || !selectedTable) {
      return;
    }
    if (queryRuneCount(queryDraft) > maxRowQueryRunes) {
      setRowsQueryError("Query is too long.");
      return;
    }
    rowsAbort.current?.abort();
    const controller = new AbortController();
    rowsAbort.current = controller;
    setAppliedQuery(queryDraft);
    setRowsQueryError("");
    setRowPage(null);
    setRowsError("");
    setLoadingRows(true);
    void loadRows(selected, selectedTable.schema, selectedTable.name, queryDraft, 0, controller);
  }

  function pageRows(nextOffset: number) {
    if (!selected || !selectedTable || !rowPage) {
      return;
    }
    rowsAbort.current?.abort();
    const controller = new AbortController();
    rowsAbort.current = controller;
    setRowPage(null);
    setRowsError("");
    setLoadingRows(true);
    void loadRows(selected, selectedTable.schema, selectedTable.name, appliedQuery, nextOffset, controller);
  }

  async function loadRows(
    db: string,
    schema: string,
    table: string,
    q: string,
    offset: number,
    controller: AbortController,
  ) {
    try {
      const pkRequest = fetchPostgresPrimaryKey(db, schema, table, { signal: controller.signal }).catch((err) => {
        if (controller.signal.aborted || isAbortError(err)) {
          throw err;
        }
        return null;
      });
      const [result, pkResult] = await Promise.all([
        fetchPostgresRows(db, schema, table, { q, offset }, { signal: controller.signal }),
        pkRequest,
      ]);
      if (controller.signal.aborted) {
        return;
      }
      if (pkResult && pkResult.status === 200 && Array.isArray(pkResult.body.primary_key)) {
        setPrimaryKey(pkResult.body.primary_key.filter((column): column is string => typeof column === "string"));
      } else {
        setPrimaryKey([]);
      }
      if (result.status === 200 && Array.isArray(result.body.columns) && Array.isArray(result.body.rows)) {
        setRowPage(result.body);
        setRowsError("");
        setRowsQueryError("");
        return;
      }
      setRowPage(null);
      if (result.status === 400 && result.body.error?.fields?.q) {
        setRowsQueryError(errorMessage(result.body, "Query is too long"));
        setRowsError("");
        return;
      }
      if (result.status === 404) {
        setRowsError(errorMessage(result.body, "Not found"));
        return;
      }
      setRowsError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setRowPage(null);
      setPrimaryKey([]);
      setRowsError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoadingRows(false);
      }
    }
  }

  function toggleSelectedPk(value: string | number | boolean) {
    const key = pkKey(value);
    setSelectedPks((current) => {
      const next = new Map(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.set(key, value);
      }
      return next;
    });
  }

  async function handleDeleteRows() {
    if (!selected || !selectedTable || deleting || truncating || dropping || ticket !== null || selectedPks.size === 0) {
      return;
    }
    if (deleteConfirmation !== selectedTable.name || deletePassword.length === 0) {
      return;
    }
    const db = selected;
    const schema = selectedTable.schema;
    const table = selectedTable.name;
    const tableConfirmation = deleteConfirmation;
    const ownerPassword = deletePassword;
    const primaryKeyValues = Array.from(selectedPks.values());
    const reloadOffset = rowPage?.offset ?? 0;
    const reloadQuery = appliedQuery;
    deleteAbort.current?.abort();
    const controller = new AbortController();
    deleteAbort.current = controller;
    setDeleting(true);
    setDeleteError("");
    try {
      const result = await deletePostgresRows(
        db,
        schema,
        table,
        csrf,
        tableConfirmation,
        ownerPassword,
        primaryKeyValues,
        { signal: controller.signal },
      );
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setSelectedPks(new Map());
        clearTicket();
        setRowsError(sessionExpired);
        return;
      }
      if (result.status === 403) {
        if (result.body.error?.code === "reauth_required") {
          setDeleteError(wrongOwnerPassword);
          setDeletePassword("");
          return;
        }
        setDeleteError(errorMessage(result.body, "Row delete is turned off."));
        return;
      }
      if (result.status === 400) {
        setDeleteError(errorMessage(result.body, "Type the exact table name to confirm deletion"));
        return;
      }
      if (result.status === 404) {
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setSelectedPks(new Map());
        setRowsError(errorMessage(result.body, "Not found"));
        return;
      }
      if (result.status === 503) {
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setSelectedPks(new Map());
        setRowsError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 200) {
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setSelectedPks(new Map());
        // The button that opened the dialog goes away with the selection.
        openerRef.current = rowsRegionRef.current;
        rowsAbort.current?.abort();
        const reload = new AbortController();
        rowsAbort.current = reload;
        setRowPage(null);
        setRowsError("");
        setLoadingRows(true);
        void loadRows(db, schema, table, reloadQuery, reloadOffset, reload);
        return;
      }
      setDeleteError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDeleteError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setDeleting(false);
      }
    }
  }

  async function handleTruncate() {
    if (!selected || truncating || dropping || revealing || rotating || creating || duplicating || deleting || ticket) {
      return;
    }
    if (truncateConfirmation !== selected || truncatePassword.length === 0) {
      return;
    }
    const db = selected;
    const databaseConfirmation = truncateConfirmation;
    const ownerPassword = truncatePassword;
    const table = selectedTable;
    const reloadOffset = rowPage?.offset ?? 0;
    const reloadQuery = appliedQuery;
    truncateAbort.current?.abort();
    const controller = new AbortController();
    truncateAbort.current = controller;
    setTruncating(true);
    setTruncateError("");
    try {
      const result = await truncatePostgresDatabase(db, databaseConfirmation, ownerPassword, csrf, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError(sessionExpired);
        clearTicket();
        return;
      }
      if (result.status === 403) {
        if (result.body.error?.code === "reauth_required") {
          setTruncateError(wrongOwnerPassword);
          setTruncatePassword("");
          return;
        }
        setTruncateError(errorMessage(result.body, "Truncate is turned off."));
        return;
      }
      if (result.status === 409) {
        setTruncateError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 400) {
        setTruncateError(errorMessage(result.body, "Type the exact database name to confirm truncate"));
        return;
      }
      if (result.status === 404) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError(errorMessage(result.body, "Not found"));
        return;
      }
      if (result.status === 503) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 200) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError("");
        setSelectedPks(new Map());
        const tablesController = selectionAbort.current ?? new AbortController();
        selectionAbort.current = tablesController;
        setLoadingTables(true);
        void loadTables(db, tablesController);
        if (table) {
          rowsAbort.current?.abort();
          const rowsReload = new AbortController();
          rowsAbort.current = rowsReload;
          setRowPage(null);
          setRowsError("");
          setLoadingRows(true);
          void loadRows(db, table.schema, table.name, reloadQuery, reloadOffset, rowsReload);
        }
        return;
      }
      setTruncateError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setTruncateError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setTruncating(false);
      }
    }
  }

  async function handleDrop() {
    if (!selected || dropping || truncating || revealing || rotating || creating || duplicating || deleting || ticket) {
      return;
    }
    if (dropConfirmation !== selected || dropPassword.length === 0) {
      return;
    }
    const db = selected;
    const databaseConfirmation = dropConfirmation;
    const ownerPassword = dropPassword;
    dropAbort.current?.abort();
    const controller = new AbortController();
    dropAbort.current = controller;
    setDropping(true);
    setDropError("");
    try {
      const result = await dropPostgresDatabase(db, databaseConfirmation, ownerPassword, csrf, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        setDropOpen(false);
        setDropConfirmation("");
        setDropPassword("");
        setDropError(sessionExpired);
        clearTicket();
        return;
      }
      if (result.status === 403) {
        if (result.body.error?.code === "reauth_required") {
          setDropError(wrongOwnerPassword);
          setDropPassword("");
          return;
        }
        setDropError(errorMessage(result.body, "Drop is turned off."));
        return;
      }
      if (result.status === 409) {
        setDropError(errorMessage(result.body, postgresUnavailable));
        return;
      }
      if (result.status === 400) {
        setDropError(errorMessage(result.body, "Type the exact database name to confirm drop"));
        return;
      }
      if (result.status === 404) {
        setDropOpen(false);
        setDropConfirmation("");
        setDropPassword("");
        setDropError(errorMessage(result.body, "Not found"));
        return;
      }
      if (result.status === 503) {
        setDropOpen(false);
        setDropConfirmation("");
        setDropPassword("");
        setDropError(errorMessage(result.body, postgresUnavailable));
        // The database can be gone although its user could not be removed.
        refreshList();
        return;
      }
      if (result.status === 200) {
        setDropOpen(false);
        setDropConfirmation("");
        setDropPassword("");
        setDropError("");
        returnToRow("");
        clearSelection();
        refreshList();
        return;
      }
      setDropError(errorMessage(result.body, postgresUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDropError(postgresUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setDropping(false);
      }
    }
  }

  const showReveal =
    !loadingDetails &&
    !loadingConnection &&
    connectionError === "" &&
    connection?.savedCredentialStatus === "present";
  const showRotate = !loadingDetails && rotationEligible(details);
  const showDuplicate = !loadingDetails && rotationEligible(details);
  const showTruncate = !loadingDetails && details !== null;
  const showDrop = !loadingDetails && details !== null;
  const showCreate = items !== null && listError === "";
  const connectionCopyDisabled = !showReveal || rotating || creating || duplicating || truncating || dropping;
  const mutationBusy = creating || revealing || rotating || duplicating || truncating || dropping || ticket !== null;
  const createDisabled = mutationBusy;
  const truncateDisabled = mutationBusy || deleting;
  const dropDisabled = mutationBusy || deleting;

  const createButton = (
    <button
      ref={createButtonRef}
      type="button"
      className="primary-button"
      disabled={createDisabled}
      onClick={() => {
        setCreateError("");
        setCreateOpen(true);
      }}
    >
      Create database
    </button>
  );
  const ticketCard = ticket ? (
    <div className="browse-ticket">
      <CredentialTicket
        kind="postgres"
        credential={ticket}
        rotateWarning={ticketRotateWarning}
        notice={revealError}
        onDismiss={dismissTicket}
      />
    </div>
  ) : null;

  return (
    <article className="databases-page browse-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Databases</h1>
            <p>Each project database has its own user, password and connection URLs.</p>
          </div>
          {showCreate ? createButton : null}
        </div>
      </header>
      {duplicateProgress ? (
        <p className="progress-note" role="status">
          <Icon name="spinner" size={16} className="spinner" />
          Duplicating database. Operation{" "}
          <span className="identifier">{displayText(duplicateProgress.id)}</span>.
        </p>
      ) : null}
      {!duplicateOpen && duplicateError ? (
        <p className="form-warning" role="alert">
          {duplicateError}
        </p>
      ) : null}
      {createOpen ? (
        <CreateDatabaseForm
          error={createError}
          submitting={creating}
          returnFocusRef={createButtonRef}
          onCancel={() => {
            if (creating) {
              return;
            }
            setCreateOpen(false);
            setCreateError("");
          }}
          onSubmit={(database, owner) => void handleCreate(database, owner)}
        />
      ) : null}
      {rotateOpen && selected ? (
        <RotatePasswordDialog
          database={selected}
          error={rotateError}
          submitting={rotating}
          returnFocusRef={openerRef}
          onCancel={() => {
            if (rotating) {
              return;
            }
            setRotateOpen(false);
            setRotateError("");
          }}
          onConfirm={(confirmation) => void handleRotate(confirmation)}
        />
      ) : null}
      {duplicateOpen && selected ? (
        <DuplicateDatabaseForm
          source={selected}
          connectionCount={details?.connection_count ?? 0}
          error={duplicateError}
          submitting={duplicating}
          returnFocusRef={openerRef}
          onCancel={() => {
            if (duplicating) {
              return;
            }
            setDuplicateOpen(false);
            setDuplicateError("");
          }}
          onSubmit={(database, owner) => void handleDuplicate(database, owner)}
        />
      ) : null}
      {deleteOpen && selectedTable ? (
        <DeleteSelectedRowsDialog
          schema={selectedTable.schema}
          table={selectedTable.name}
          selectedCount={selectedPks.size}
          confirmation={deleteConfirmation}
          password={deletePassword}
          error={deleteError}
          submitting={deleting}
          returnFocusRef={openerRef}
          onConfirmationChange={setDeleteConfirmation}
          onPasswordChange={setDeletePassword}
          onCancel={() => {
            if (deleting) {
              return;
            }
            setDeleteOpen(false);
            setDeleteError("");
            setDeleteConfirmation("");
            setDeletePassword("");
          }}
          onConfirm={() => void handleDeleteRows()}
        />
      ) : null}
      {truncateOpen && selected ? (
        <TruncateProjectDataDialog
          database={selected}
          confirmation={truncateConfirmation}
          password={truncatePassword}
          error={truncateError}
          submitting={truncating}
          returnFocusRef={openerRef}
          onConfirmationChange={setTruncateConfirmation}
          onPasswordChange={setTruncatePassword}
          onCancel={() => {
            if (truncating) {
              return;
            }
            setTruncateOpen(false);
            setTruncateError("");
            setTruncateConfirmation("");
            setTruncatePassword("");
          }}
          onConfirm={() => void handleTruncate()}
        />
      ) : null}
      {dropOpen && selected ? (
        <DropDatabaseDialog
          database={selected}
          confirmation={dropConfirmation}
          password={dropPassword}
          error={dropError}
          submitting={dropping}
          returnFocusRef={openerRef}
          onConfirmationChange={setDropConfirmation}
          onPasswordChange={setDropPassword}
          onCancel={() => {
            if (dropping) {
              return;
            }
            setDropOpen(false);
            setDropError("");
            setDropConfirmation("");
            setDropPassword("");
          }}
          onConfirm={() => void handleDrop()}
        />
      ) : null}
      {selected ? null : ticketCard}
      <div className={selected ? "browse browse-inspecting" : "browse"}>
        <div ref={paneRef} className="browse-pane" tabIndex={-1}>
          {listError ? (
            <p className="form-warning" role="alert">
              {listError}
            </p>
          ) : items === null ? (
            <>
              <p className="visually-hidden">Loading databases.</p>
              <ListPlaceholder />
            </>
          ) : items.length === 0 ? (
            <div className="empty-state">
              <EngineMark service="postgres" size={32} />
              <h2>No project databases yet.</h2>
              <p className="muted-copy">
                Create one and Redgres sets up its user, its password and the connection URL for your app.
              </p>
            </div>
          ) : (
            <ul className="browse-list" aria-label="Databases">
              {items.map((item) => {
                const name = item.name ?? "";
                if (!name) {
                  return null;
                }
                return (
                  <li key={name}>
                    <button
                      type="button"
                      className="browse-row"
                      data-row={name}
                      aria-current={selected === name ? "true" : undefined}
                      onClick={() => void openDetails(name)}
                    >
                      <span className="browse-row-name identifier">
                        <NameText value={name} />
                      </span>{" "}
                      <span className="browse-row-about">
                        <span className="identifier">
                          <NameText value={item.owner ?? ""} />
                        </span>
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
          {truncated ? <p className="form-warning">List truncated at 500 databases.</p> : null}
        </div>
        {selected ? (
          <div className="browse-detail">
            {ticketCard}
            <section
              ref={inspectorRef}
              className="inspector db-inspector"
              aria-label="Database details"
              aria-busy={loadingDetails || loadingConnection || loadingTables || loadingRows}
              tabIndex={-1}
            >
              <header className="inspector-head">
                <button
                  type="button"
                  className="text-button quiet-button inspector-back"
                  title="Back to databases"
                  onClick={backToDatabases}
                >
                  <Icon name="arrow-left" size={16} />
                  <Icon name="close" size={16} />
                  <span className="inspector-back-label">Back to databases</span>
                </button>
                <div className="inspector-title">
                  <h2 className="identifier">
                    <NameText value={selected} />
                  </h2>
                  {details ? (
                    <p className="muted-copy">
                      {[
                        details.size && formatPostgresSize(details.size),
                        details.connection_count == null
                          ? null
                          : `${details.connection_count} open ${details.connection_count === 1 ? "connection" : "connections"}`,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                    </p>
                  ) : null}
                  {loadingDetails ? (
                    <p className="muted-copy" role="status">
                      Loading details.
                    </p>
                  ) : null}
                </div>
                {showReveal || showRotate || showDuplicate ? (
                  <div className="form-actions">
                    {showReveal ? (
                      <button
                        type="button"
                        className="text-button"
                        disabled={mutationBusy && !revealing}
                        aria-disabled={revealing || undefined}
                        onClick={(event) => {
                          openerRef.current = event.currentTarget;
                          void handleReveal();
                        }}
                      >
                        <Icon name="eye" size={16} />
                        Reveal
                      </button>
                    ) : null}
                    {showRotate ? (
                      <button
                        type="button"
                        className="text-button"
                        disabled={mutationBusy}
                        onClick={(event) => {
                          openerRef.current = event.currentTarget;
                          setRotateError("");
                          setRotateOpen(true);
                        }}
                      >
                        <Icon name="refresh" size={16} />
                        Rotate
                      </button>
                    ) : null}
                    {showDuplicate ? (
                      <button
                        type="button"
                        className="text-button"
                        disabled={mutationBusy}
                        onClick={(event) => {
                          openerRef.current = event.currentTarget;
                          setDuplicateError("");
                          setDuplicateOpen(true);
                        }}
                      >
                        <Icon name="duplicate" size={16} />
                        Duplicate
                      </button>
                    ) : null}
                  </div>
                ) : null}
              </header>
              {detailsError ? (
                <p className="form-warning" role="alert">
                  {detailsError}
                </p>
              ) : null}
              {loadingConnection ? (
                <p className="visually-hidden" role="status">
                  Loading connection.
                </p>
              ) : null}
              {connectionError ? (
                <p className="form-warning" role="alert">
                  {connectionError}
                </p>
              ) : null}
              {connection ? (
                <ConnectionFacts
                  urls={connection}
                  copyDisabled={connectionCopyDisabled}
                  copyBusy={copying || revealing}
                  copied={copiedUrl}
                  onCopy={(kind, button) => {
                    openerRef.current = button;
                    void handleCopyUrl(kind);
                  }}
                />
              ) : null}
              {revealError && !ticket ? (
                <p className="form-warning" role="alert">
                  {revealError}
                </p>
              ) : null}
              <div className="db-section">
                <h3>Tables</h3>
                {loadingTables ? (
                  <p className="muted-copy" role="status">
                    Loading tables.
                  </p>
                ) : null}
                {tablesError ? (
                  <p className="form-warning" role="alert">
                    {tablesError}
                  </p>
                ) : null}
                {tablesTruncated ? <p className="form-warning">Table list truncated at 500 tables.</p> : null}
                {tables && tables.length === 0 && !tablesError ? <p className="muted-copy">No tables.</p> : null}
                {tables && tables.length > 0 ? (
                  <TableNameList
                    tables={tables}
                    selected={selectedTable}
                    onSelect={openTable}
                    onBack={closeTable}
                    rows={
                      selectedTable ? (
                        <RowsPanel
                          regionRef={rowsRegionRef}
                          table={selectedTable}
                          page={rowPage}
                          error={rowsError}
                          queryError={rowsQueryError}
                          loading={loadingRows}
                          queryDraft={queryDraft}
                          onQueryDraftChange={setQueryDraft}
                          onSearch={applySearch}
                          onPrevious={() => pageRows(Math.max(0, (rowPage?.offset ?? 0) - (rowPage?.limit ?? 0)))}
                          onNext={() => pageRows((rowPage?.offset ?? 0) + (rowPage?.limit ?? 0))}
                          primaryKey={primaryKey}
                          selectedPks={selectedPks}
                          ticketOpen={ticket !== null}
                          deleting={deleting}
                          onToggleSelected={toggleSelectedPk}
                          onDeleteSelected={(event) => {
                            openerRef.current = event.currentTarget;
                            setDeleteError("");
                            setDeleteOpen(true);
                          }}
                        />
                      ) : null
                    }
                  />
                ) : null}
              </div>
              {details ? (
                <div className="db-section">
                  <h3>Settings</h3>
                  <DetailsFacts details={details} />
                </div>
              ) : null}
              {!truncateOpen && truncateError ? (
                <p className="form-warning" role="alert">
                  {truncateError}
                </p>
              ) : null}
              {!dropOpen && dropError ? (
                <p className="form-warning" role="alert">
                  {dropError}
                </p>
              ) : null}
              {showTruncate || showDrop ? (
                <div className="danger-zone">
                  {showTruncate ? (
                    <div className="danger-zone-row">
                      <div>
                        <h3>Empty every table</h3>
                        <p>The tables stay; all their rows are gone.</p>
                      </div>
                      <button
                        type="button"
                        className="danger-button"
                        disabled={truncateDisabled}
                        onClick={(event) => {
                          openerRef.current = event.currentTarget;
                          setTruncateError("");
                          setTruncateOpen(true);
                        }}
                      >
                        Truncate
                      </button>
                    </div>
                  ) : null}
                  {showDrop ? (
                    <div className="danger-zone-row">
                      <div>
                        <h3>Delete this database</h3>
                        <p>
                          The database and all its data are gone. Needs a backup from the last 24 hours that passed its
                          restore test and was copied off this server.
                        </p>
                      </div>
                      <button
                        type="button"
                        className="danger-button"
                        disabled={dropDisabled}
                        onClick={(event) => {
                          openerRef.current = event.currentTarget;
                          setDropError("");
                          setDropOpen(true);
                        }}
                      >
                        Drop
                      </button>
                    </div>
                  ) : null}
                </div>
              ) : null}
            </section>
          </div>
        ) : null}
      </div>
    </article>
  );
}

function ListPlaceholder() {
  return (
    <div className="browse-list browse-list-loading" aria-hidden="true">
      {Array.from({ length: 6 }, (_, index) => (
        <div key={index}>
          <div className="browse-row">
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
        </div>
      ))}
    </div>
  );
}

function TableNameList({
  tables,
  selected,
  onSelect,
  onBack,
  rows,
}: {
  tables: TableItem[];
  selected: SelectedTable | null;
  onSelect: (table: SelectedTable) => void;
  onBack: () => void;
  rows: ReactNode;
}) {
  const listRef = useRef<HTMLUListElement | null>(null);
  const opened = useRef<SelectedTable | null>(null);

  useEffect(() => {
    if (!selected && opened.current) {
      const { schema, name } = opened.current;
      const items = listRef.current?.querySelectorAll<HTMLButtonElement>(".table-name-item") ?? [];
      Array.from(items)
        .find((item) => item.dataset.schema === schema && item.dataset.table === name)
        ?.focus();
    }
    opened.current = selected;
  }, [selected]);

  return (
    <>
      {selected ? (
        <button type="button" className="text-button quiet-button table-back" onClick={onBack}>
          <Icon name="arrow-left" size={16} />
          Back to tables
        </button>
      ) : null}
      <ul ref={listRef} className={selected ? "table-name-list table-name-list-inspecting" : "table-name-list"}>
        {tables.flatMap((table) => {
          const schema = table.schema ?? "";
          const name = table.name ?? "";
          if (!schema || !name) {
            return [];
          }
          const active = selected?.schema === schema && selected?.name === name;
          return [
            <li key={`${schema}.${name}`} className={active ? "is-selected" : undefined}>
              <button
                type="button"
                className={active ? "table-name-item table-name-item-active" : "table-name-item"}
                data-schema={schema}
                data-table={name}
                aria-label={`Schema ${schema} Table ${name}`}
                aria-current={active ? "true" : undefined}
                onClick={() => onSelect({ schema, name })}
              >
                <Icon name="table" size={16} />
                <span className="table-name">
                  <span className="identifier table-schema">{schema}</span>
                  <span className="identifier">{name}</span>
                </span>
              </button>
            </li>,
            active ? (
              <li key={`${schema}.${name}.rows`} className="table-rows-slot is-selected">
                {rows}
              </li>
            ) : null,
          ];
        })}
      </ul>
    </>
  );
}

function RowsPanel({
  regionRef,
  table,
  page,
  error,
  queryError,
  loading,
  queryDraft,
  onQueryDraftChange,
  onSearch,
  onPrevious,
  onNext,
  primaryKey,
  selectedPks,
  ticketOpen,
  deleting,
  onToggleSelected,
  onDeleteSelected,
}: {
  regionRef: RefObject<HTMLElement | null>;
  table: SelectedTable;
  page: RowPage | null;
  error: string;
  queryError: string;
  loading: boolean;
  queryDraft: string;
  onQueryDraftChange: (value: string) => void;
  onSearch: () => void;
  onPrevious: () => void;
  onNext: () => void;
  primaryKey: string[];
  selectedPks: Map<string, string | number | boolean>;
  ticketOpen: boolean;
  deleting: boolean;
  onToggleSelected: (value: string | number | boolean) => void;
  onDeleteSelected: (event: MouseEvent<HTMLButtonElement>) => void;
}) {
  const columns = page?.columns ?? [];
  const rows = page?.rows ?? [];
  const offset = page?.offset ?? 0;
  const total = page?.total ?? 0;
  const previousDisabled = page == null || offset === 0;
  const nextDisabled = page == null || offset + rows.length >= total;
  const range =
    rows.length > 0
      ? `${(offset + 1).toLocaleString("en-US")}–${(offset + rows.length).toLocaleString("en-US")} of ${total.toLocaleString("en-US")}`
      : "";
  const pkColumn = primaryKey.length === 1 ? primaryKey[0] : "";
  const showDelete = !loading && pkColumn !== "";
  const deleteDisabled = deleting || ticketOpen || selectedPks.size === 0;

  return (
    <section
      ref={regionRef}
      className="rows-region"
      tabIndex={-1}
      aria-label={`Rows for ${table.schema}.${table.name}`}
      aria-busy={loading}
    >
      <h3 className="rows-title">
        <span className="identifier">{table.schema}</span>
        <span className="muted-copy">.</span>
        <span className="identifier">{table.name}</span>
      </h3>
      <form
        className="row-search"
        onSubmit={(event) => {
          event.preventDefault();
          onSearch();
        }}
      >
        <div className="row-search-field">
          <label htmlFor="row-query">Search rows</label>
          <input
            id="row-query"
            autoComplete="off"
            value={queryDraft}
            onChange={(event) => onQueryDraftChange(event.target.value)}
            aria-invalid={queryError ? true : undefined}
            aria-describedby={queryError ? "row-query-hint row-query-error" : "row-query-hint"}
          />
        </div>
        <button type="submit" className="text-button">
          Search
        </button>
        {showDelete ? (
          <button
            type="button"
            className="danger-button danger-button-quiet row-delete"
            disabled={deleteDisabled}
            onClick={onDeleteSelected}
          >
            Delete selected
          </button>
        ) : null}
        <p id="row-query-hint" className="muted-copy">
          Finds rows where any column contains this text, up to 128 characters.
        </p>
      </form>
      {queryError ? (
        <p id="row-query-error" className="form-error" role="alert">
          {queryError}
        </p>
      ) : null}
      {loading ? (
        <p className="muted-copy" role="status">
          Loading rows.
        </p>
      ) : null}
      {error ? (
        <p className="form-warning" role="alert">
          {error}
        </p>
      ) : null}
      {page && rows.length === 0 && !error ? (
        <p className="muted-copy" role="status">
          No rows.
        </p>
      ) : null}
      {page && rows.length > 0 && !error ? (
        <RowGrid
          schema={table.schema}
          table={table.name}
          columns={columns}
          rows={rows}
          pkColumn={pkColumn}
          selectedPks={selectedPks}
          onToggleSelected={onToggleSelected}
        />
      ) : null}
      {page && !error ? (
        <div className="row-pager">
          {range ? (
            <p className="muted-copy metric" role="status">
              {range}
            </p>
          ) : null}
          <button type="button" className="text-button" disabled={previousDisabled} onClick={onPrevious}>
            Previous
          </button>
          <button type="button" className="text-button" disabled={nextDisabled} onClick={onNext}>
            Next
          </button>
        </div>
      ) : null}
    </section>
  );
}

function RowGrid({
  schema,
  table,
  columns,
  rows,
  pkColumn,
  selectedPks,
  onToggleSelected,
}: {
  schema: string;
  table: string;
  columns: string[];
  rows: Array<Record<string, unknown>>;
  pkColumn: string;
  selectedPks: Map<string, string | number | boolean>;
  onToggleSelected: (value: string | number | boolean) => void;
}) {
  const showSelect = pkColumn !== "";
  return (
    <div className="row-grid-wrap">
      <table className="row-grid">
        <caption className="visually-hidden">
          Rows for {schema}.{table}
        </caption>
        <thead>
          <tr>
            {showSelect ? (
              <th className="row-select" scope="col">
                <span className="visually-hidden">Select</span>
              </th>
            ) : null}
            {columns.map((column) => (
              <th key={column} scope="col">
                <span className="identifier">{column}</span>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((row, index) => {
            const scalar = showSelect ? pkScalar(row[pkColumn]) : null;
            const key = scalar === null ? String(index) : pkKey(scalar);
            return (
              <tr key={key}>
                {showSelect ? (
                  <td className="row-select">
                    {scalar === null ? null : (
                      <label className="row-select-label">
                        <input
                          type="checkbox"
                          checked={selectedPks.has(pkKey(scalar))}
                          onChange={() => onToggleSelected(scalar)}
                          aria-label={`Select row ${displayText(String(scalar))}`}
                        />
                      </label>
                    )}
                  </td>
                ) : null}
                {columns.map((column) => {
                  const cell = formatCell(row[column]);
                  return (
                    <td key={column} className={cell.nullish ? "muted-copy" : "identifier"}>
                      {cell.text}
                    </td>
                  );
                })}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function formatCell(value: unknown): { text: string; nullish: boolean } {
  if (value === null || value === undefined) {
    return { text: "Null", nullish: true };
  }
  if (typeof value === "boolean" || typeof value === "number" || typeof value === "string") {
    return { text: String(value), nullish: false };
  }
  try {
    return { text: JSON.stringify(value), nullish: false };
  } catch {
    return { text: "Null", nullish: true };
  }
}

function ConnectionFacts({
  urls,
  copyDisabled,
  copyBusy,
  copied,
  onCopy,
}: {
  urls: ConnectionUrls;
  copyDisabled: boolean;
  copyBusy: boolean;
  copied: UrlKind | null;
  onCopy: (kind: UrlKind, button: HTMLButtonElement) => void;
}) {
  const directUrl = urls.maskedDirectUrl;
  const pooledUrl = urls.maskedPooledUrl;
  if (!directUrl && !pooledUrl) {
    return null;
  }
  return (
    <div className="db-connect">
      <dl>
        {directUrl ? (
          <ConnectionRow
            label="Direct URL"
            about="For migrations and long sessions"
            url={directUrl}
            copyDisabled={copyDisabled}
            copyBusy={copyBusy}
            copied={copied === "direct"}
            onCopy={(button) => onCopy("direct", button)}
          />
        ) : null}
        {pooledUrl ? (
          <ConnectionRow
            label="Pooled URL"
            about="For web apps with many short requests"
            url={pooledUrl}
            copyDisabled={copyDisabled}
            copyBusy={copyBusy}
            copied={copied === "pooled"}
            onCopy={(button) => onCopy("pooled", button)}
          />
        ) : null}
      </dl>
      <p className="muted-copy">The copied URL contains the real password.</p>
      {copied ? (
        <p className="visually-hidden" role="status">
          {copied === "direct" ? "Direct URL" : "Pooled URL"} copied.
        </p>
      ) : null}
    </div>
  );
}

function ConnectionRow({
  label,
  about,
  url,
  copyDisabled,
  copyBusy,
  copied,
  onCopy,
}: {
  label: string;
  about: string;
  url: string;
  copyDisabled: boolean;
  copyBusy: boolean;
  copied: boolean;
  onCopy: (button: HTMLButtonElement) => void;
}) {
  return (
    <div className="db-connect-row">
      <dt>{label}</dt>
      <dd className="bidi-isolate identifier masked-connection-url">
        <UrlText value={url} />
      </dd>
      <dd className="db-connect-about muted-copy">{about}</dd>
      <dd className="db-connect-copy">
        <CopyButton
          label={`Copy ${label}`}
          copied={copied}
          disabled={copyDisabled}
          aria-disabled={copyBusy || undefined}
          onClick={(event) => onCopy(event.currentTarget)}
        />
      </dd>
    </div>
  );
}

function DetailsFacts({ details }: { details: DatabaseDetails }) {
  return (
    <dl className="fact-list">
      <Fact label="Owner" value={details.owner ?? "—"} kind="identifier" />
      <Fact label="Saved credential" value={savedCredentialCopy(details.saved_credential?.status)} />
      <Fact label="Collation" value={details.collation ?? "—"} kind="identifier" />
      <Fact label="Character type" value={details.ctype ?? "—"} kind="identifier" />
      <Fact label="Anyone can connect" value={yesNo(details.security?.public_can_connect)} />
      <Fact label="Owner is superuser" value={yesNo(details.security?.owner_is_superuser)} />
      <Fact label="Owner can log in" value={yesNo(details.security?.owner_can_login)} />
      <Fact label="Owner can create databases" value={yesNo(details.security?.owner_createdb)} />
      <Fact label="Owner can create roles" value={yesNo(details.security?.owner_createrole)} />
      <Fact label="Owner can replicate" value={yesNo(details.security?.owner_replication)} />
    </dl>
  );
}

function Fact({
  label,
  value,
  kind,
}: {
  label: string;
  value: string;
  kind?: "identifier" | "metric";
}) {
  return (
    <div>
      <dt>{label}</dt>
      <dd className={kind === "identifier" ? "identifier" : kind === "metric" ? "metric" : undefined}>{value}</dd>
    </div>
  );
}

function savedCredentialCopy(status: string | undefined): string {
  if (status === "present") {
    return "Saved";
  }
  if (status === "missing") {
    return "Not saved";
  }
  return "Not available";
}

function yesNo(value: boolean | undefined): string {
  if (value === true) {
    return "Yes";
  }
  if (value === false) {
    return "No";
  }
  return "—";
}
