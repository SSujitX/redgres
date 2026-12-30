import { useEffect, useRef, useState } from "react";
import { loadMessage, noAnswer, rotationUnanswered, sessionExpired } from "../../api/client";
import { fetchOperation } from "../../api/operations";
import {
  createPostgresDatabase,
  dropPostgresDatabase,
  duplicatePostgresDatabase,
  errorMessage,
  fetchPostgresConnection,
  fetchPostgresDatabase,
  followPostgresDatabases,
  revealPostgresConnection,
  rotatePostgresCredentials,
  setPostgresConnectionLimit,
  truncatePostgresDatabase,
  type DatabaseDetails,
  type DatabaseListItem,
} from "../../api/postgres";
import { urlReach, type UrlReach } from "../../api/postgresAccess";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import ConnectionRow from "../../components/ConnectionRow";
import Icon, { EngineMark } from "../../components/icons";
import { confirmLeave } from "../../components/leaveGuard";
import ItemStrip from "../../components/ItemStrip";
import LoadProblem from "../../components/LoadProblem";
import NameText from "../../components/NameText";
import UrlReachNote from "../../components/UrlReachNote";
import { useInspectorFocus } from "../../components/useInspectorFocus";
import type { SectionId, SettingsPart, UpdatesPart } from "../../nav";
import { headingPlace } from "../docs/places";
import { isForeign, keptWords, takenWith, whyGone } from "../backups/backupText";
import { dropRefusal, type DropRefusal } from "../backups/dropRefusal";
import RestoreDialog, { type RestoreStart } from "../backups/RestoreDialog";
import { useBackupsBeside } from "../backups/useBackupsBeside";
import CredentialTicket, { type ShownCredential } from "../redis/CredentialTicket";
import { useChangeSwitches } from "../data/useChangeSwitches";
import ConnectionLimitDialog from "./ConnectionLimitDialog";
import CreateDatabaseForm from "./CreateDatabaseForm";
import DatabaseExtensions from "./DatabaseExtensions";
import DropDatabaseDialog from "./DropDatabaseDialog";
import DuplicateDatabaseForm from "./DuplicateDatabaseForm";
import MadeByHand from "./MadeByHand";
import RotatePasswordDialog from "./RotatePasswordDialog";
import TableBrowser from "./TableBrowser";
import TruncateProjectDataDialog from "./TruncateProjectDataDialog";
import { inForm, type UrlForm } from "./urlForm";
import UrlFormChoice from "./UrlFormChoice";
import { returnFocus } from "../../hooks/useFocusTrap";
import { displayText } from "../../text/displayText";
import { formatPostgresSize } from "../../text/formatBytes";
import { copyRefused, copyText, copyTextFromPromise } from "../../text/copyText";

const gone = "This database no longer exists.";
const passwordGone = "This database or its saved password no longer exists.";
const listMissing = "the databases cannot be listed";
const detailsMissing = "this database cannot be shown";
const urlsMissing = "the connection URLs cannot be shown";
const sizeUnknown = "Size unknown";
const sizeMeasured = "Measuring";
const noRights = "Redgres has no rights on the user of this database, see above.";
const moveInArticle = "postgres-move-in";
const copyBlocked = `${copyRefused} Use the copy buttons below.`;
const uncheckedCopy = "Copied. Redgres could not check whether PostgreSQL still accepts this password.";
const isolationRollbackCopy = "The source database ownership or CONNECT ACL changed during duplicate. The clone was rolled back.";

type ConnectionUrls = {
  savedCredentialStatus: string;
  maskedDirectUrl: string | null;
  maskedPooledUrl: string | null;
  reach: UrlReach | undefined;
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
  shown.reach = urlReach(urls?.reach);
  shown.unchecked = record.unchecked === true;
  return shown;
}

function rotationEligible(details: DatabaseDetails | null): boolean {
  if (!details) {
    return false;
  }
  const owner = details.owner ?? "";
  if (owner === "" || details.managed === false) {
    return false;
  }
  return details.security?.owner_can_login === true && details.security?.owner_is_superuser === false;
}

type UrlKind = "direct" | "pooled";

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

type DatabasesPageProps = {
  csrf?: string;
  focusDatabase?: string | null;
  focusNonce?: number;
  openCreate?: boolean;
  onCreateIntentConsumed?: () => void;
  /** Which database is open now, for the way back. */
  onOpened?: (name: string | null) => void;
  onOpenSettings?: (part: SettingsPart) => void;
  onOpenUpdates?: (part: UpdatesPart) => void;
  onNavigate?: (id: SectionId) => void;
  onSelectArticle?: (id: string, place?: string) => void;
};

/** The reason stands below the URLs, on a phone out of sight of the button that was pressed. */
function showProblem(problem: HTMLElement | null) {
  problem?.scrollIntoView?.({ block: "nearest" });
}

export default function DatabasesPage({
  csrf = "",
  focusDatabase = null,
  focusNonce = 0,
  openCreate = false,
  onCreateIntentConsumed,
  onOpened,
  onOpenSettings = () => {},
  onOpenUpdates = () => {},
  onNavigate = () => {},
  onSelectArticle = () => {},
}: DatabasesPageProps) {
  const [items, setItems] = useState<DatabaseListItem[] | null>(null);
  /** PostgreSQL still measures the databases, and those without a size get one in a moment. */
  const [measuring, setMeasuring] = useState(false);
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
  /** What the server said when only a new password helps. */
  const [outdated, setOutdated] = useState("");
  const [copying, setCopying] = useState(false);
  /** The URL that is in the clipboard now, so its button can say so. Never the value. */
  const [copiedUrl, setCopiedUrl] = useState<UrlKind | null>(null);
  /** For which kind of program the URLs are written, while this page is open. */
  const [urlForm, setUrlForm] = useState<UrlForm>("most");
  const [limitOpen, setLimitOpen] = useState(false);
  const [limitError, setLimitError] = useState("");
  const [limiting, setLimiting] = useState(false);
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
  /** Why the backup of the database forbids to delete it. */
  const [dropRefused, setDropRefused] = useState<DropRefusal | null>(null);
  /** The backup of which the owner says that he has the file. */
  const [ownFile, setOwnFile] = useState("");
  const { backups, read: readBackups } = useBackupsBeside();
  /** What the dialog for a restore starts with. */
  const [restoreFrom, setRestoreFrom] = useState<RestoreStart | null>(null);
  const selectionAbort = useRef<AbortController | null>(null);
  /** Grows when every table was emptied, so that the tables and rows load again. */
  const [dataVersion, setDataVersion] = useState(0);
  const permissions = useChangeSwitches(csrf);
  const truncateAbort = useRef<AbortController | null>(null);
  const dropAbort = useRef<AbortController | null>(null);
  const paneRef = useRef<HTMLDivElement | null>(null);
  const inspectorRef = useRef<HTMLElement | null>(null);
  const returnToRow = useInspectorFocus(selected, paneRef, inspectorRef);

  async function loadList(controller: AbortController) {
    try {
      await followPostgresDatabases(controller.signal, (result) => {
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
          setMeasuring(result.body.sizes_pending === true);
          setTruncated(result.body.truncated === true);
          setListError("");
          return;
        }
        setItems(null);
        setListError(loadMessage(result, listMissing));
      });
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setItems(null);
      setListError(loadMessage(null, listMissing));
    }
  }

  useEffect(() => {
    const controller = new AbortController();
    listAbort.current = controller;
    void loadList(controller);
    return () => {
      controller.abort();
      selectionAbort.current?.abort();
      revealAbort.current?.abort();
      rotateAbort.current?.abort();
      duplicateAbort.current?.abort();
      truncateAbort.current?.abort();
      dropAbort.current?.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the page opens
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
    if (ticket === null && returnFocusAfterTicket.current) {
      returnFocusAfterTicket.current = false;
      // The button below a password that no longer works goes away with it.
      returnFocus(openerRef.current?.isConnected ? openerRef.current : inspectorRef.current);
    }
  }, [ticket]);

  function clearTruncateSecrets() {
    setTruncateOpen(false);
    setTruncateConfirmation("");
    setTruncatePassword("");
    setTruncateError("");
    setTruncating(false);
  }

  function clearDropSecrets() {
    closeDrop();
    setDropError("");
    setDropping(false);
  }

  function closeDrop() {
    setDropOpen(false);
    setDropConfirmation("");
    setDropPassword("");
    setDropRefused(null);
    setOwnFile("");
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
    revealAbort.current?.abort();
    rotateAbort.current?.abort();
    duplicateAbort.current?.abort();
    truncateAbort.current?.abort();
    setSelected(null);
    onOpened?.(null);
    setDetails(null);
    setDetailsError("");
    setLoadingDetails(false);
    setConnection(null);
    setConnectionError("");
    setLoadingConnection(false);
    clearTicket();
    clearTruncateSecrets();
  }

  function loadListAgain() {
    listAbort.current?.abort();
    const controller = new AbortController();
    listAbort.current = controller;
    setItems(null);
    setListError("");
    void loadList(controller);
  }

  /** Everything that is shown of the open database, also the tables below. */
  function loadOpenAgain(name: string) {
    selectionAbort.current?.abort();
    const controller = new AbortController();
    selectionAbort.current = controller;
    setDetailsError("");
    setLoadingDetails(true);
    setConnectionError("");
    setLoadingConnection(true);
    void loadDetails(name, controller);
    void loadConnection(name, controller);
    setDataVersion((version) => version + 1);
  }

  function openDetails(name: string) {
    selectionAbort.current?.abort();
    revealAbort.current?.abort();
    rotateAbort.current?.abort();
    duplicateAbort.current?.abort();
    truncateAbort.current?.abort();
    dropAbort.current?.abort();
    const controller = new AbortController();
    selectionAbort.current = controller;
    setSelected(name);
    onOpened?.(name);
    setDetails(null);
    setDetailsError("");
    setLoadingDetails(true);
    setConnection(null);
    setConnectionError("");
    setLoadingConnection(true);
    setPendingSelect(null);
    clearTicket();
    clearTruncateSecrets();
    clearDropSecrets();
    setLimitOpen(false);
    setLimitError("");
    void loadDetails(name, controller);
    void loadConnection(name, controller);
  }

  useEffect(() => {
    if (!focusDatabase) {
      return;
    }
    openDetails(focusDatabase);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- a press on another page opens it, also the same one again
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
      setDetailsError(result.status === 404 ? gone : loadMessage(result, detailsMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDetails(null);
      setDetailsError(loadMessage(null, detailsMissing));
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
      if (result.status === 200) {
        setConnection({
          savedCredentialStatus: result.body.saved_credential?.status ?? "",
          maskedDirectUrl: presentUrl(result.body.masked_direct_url),
          maskedPooledUrl: presentUrl(result.body.masked_pooled_url),
          reach: urlReach(result.body.reach),
        });
        setConnectionError("");
        return;
      }
      setConnection(null);
      setConnectionError(result.status === 404 ? gone : loadMessage(result, urlsMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setConnection(null);
      setConnectionError(loadMessage(null, urlsMissing));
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
      const reason = result.status === 401 ? sessionExpired : result.status === 404 ? passwordGone : errorMessage(result.body, noAnswer);
      setRevealError(reason);
      setOutdated(result.status === 409 && reason.includes("Rotate") ? reason : "");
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
        setRevealError(noAnswer);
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
      const copied = await copyText(inForm((kind === "direct" ? ticket.directUrl : ticket.pooledUrl) ?? "", urlForm));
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
        return inForm(url, urlForm);
      });
      if (controller.signal.aborted) {
        return;
      }
      if (copied) {
        setCopiedUrl(kind);
        if ((shown as ShownCredential | null)?.unchecked) {
          setRevealError(uncheckedCopy);
        }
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
        setRevealError(noAnswer);
      } else {
        setRevealError((reason) => reason || noAnswer);
      }
    } finally {
      if (revealAbort.current === controller) {
        setCopying(false);
      }
    }
  }

  /** What was copied before was written for the other kind of program. */
  function chooseUrlForm(form: UrlForm) {
    if (copying) {
      revealAbort.current?.abort();
      setCopying(false);
    }
    setCopiedUrl(null);
    setUrlForm(form);
  }

  async function handleLimit(limit: number | null) {
    const controller = selectionAbort.current;
    if (!selected || !controller || limiting) {
      return;
    }
    setLimiting(true);
    setLimitError("");
    try {
      const result = await setPostgresConnectionLimit(selected, limit, csrf, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200) {
        setLimitOpen(false);
        void loadDetails(selected, controller);
        return;
      }
      setLimitError(result.status === 401 ? sessionExpired : result.status === 404 ? gone : errorMessage(result.body, noAnswer));
    } catch {
      if (!controller.signal.aborted) {
        setLimitError(noAnswer);
      }
    } finally {
      // An answer that is not wanted any more must not lock the dialog of the next database.
      setLimiting(false);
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
          errorMessage(result.body, result.status === 403 ? "This PostgreSQL name is protected" : "Type the database name exactly to confirm rotation"),
        );
        return;
      }
      if (result.status === 404) {
        setRotateOpen(false);
        setRotateError("");
        setTicket(null);
        setRevealError(gone);
        return;
      }
      if (result.status === 503) {
        setRotateOpen(false);
        setRotateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, rotationUnanswered));
        return;
      }
      if (result.status === 200) {
        const shown = parsePostgresCredential(result.body.credential);
        if (!shown) {
          setRotateError(errorMessage(result.body, rotationUnanswered));
          return;
        }
        setRotateOpen(false);
        setRotateError("");
        setRevealError("");
        setTicketRotateWarning(true);
        setTicket(shown);
        return;
      }
      setRotateError(errorMessage(result.body, rotationUnanswered));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setRotateError(rotationUnanswered);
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
          setCreateError(errorMessage(result.body, noAnswer));
          return;
        }
        const createdName = typeof result.body.resource?.name === "string" && result.body.resource.name !== "" ? result.body.resource.name : database;
        setCreateOpen(false);
        setCreateError("");
        setTicketRotateWarning(false);
        setTicket(shown);
        setPendingSelect(createdName);
        refreshList();
        return;
      }
      setCreateError(errorMessage(result.body, noAnswer));
    } catch {
      setCreateError(noAnswer);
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

  async function pollDuplicateOperation(operationId: string, submittedName: string, controller: AbortController): Promise<string | null> {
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
        setDuplicateError(noAnswer);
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
        setDuplicateError(errorMessage(result.body, noAnswer));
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
        setDuplicateError(message !== "" ? message : noAnswer);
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
        setRevealError(gone);
        return;
      }
      if (result.status === 503) {
        const copy = errorMessage(result.body, noAnswer);
        if (copy === isolationRollbackCopy) {
          setDuplicateError(isolationRollbackCopy);
          return;
        }
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicket(null);
        setRevealError(errorMessage(result.body, noAnswer));
        return;
      }
      if (result.status === 202) {
        const operation = asRecord(result.body.operation);
        const operationId = operation ? stringField(operation, "id") : "";
        if (!isOperationId(operationId)) {
          setDuplicateError(errorMessage(result.body, noAnswer));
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
          setDuplicateError(errorMessage(result.body, noAnswer));
          return;
        }
        const createdName = typeof result.body.resource?.name === "string" && result.body.resource.name !== "" ? result.body.resource.name : database;
        setDuplicateOpen(false);
        setDuplicateError("");
        setTicketRotateWarning(false);
        setTicket(shown);
        setPendingSelect(createdName);
        refreshList();
        return;
      }
      setDuplicateError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDuplicateProgress(null);
      setDuplicateError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setDuplicating(false);
      }
    }
  }

  async function handleTruncate() {
    if (!selected || truncating || dropping || revealing || rotating || creating || duplicating || ticket) {
      return;
    }
    if (truncateConfirmation !== selected || truncatePassword.length === 0) {
      return;
    }
    const db = selected;
    const databaseConfirmation = truncateConfirmation;
    const ownerPassword = truncatePassword;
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
        setTruncateError(errorMessage(result.body, "Emptying tables is turned off."));
        return;
      }
      if (result.status === 409) {
        setTruncateError(errorMessage(result.body, noAnswer));
        return;
      }
      if (result.status === 400) {
        setTruncateError(errorMessage(result.body, "Type the exact database name to confirm"));
        return;
      }
      if (result.status === 404) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError(gone);
        return;
      }
      if (result.status === 503) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError(errorMessage(result.body, noAnswer));
        return;
      }
      if (result.status === 200) {
        setTruncateOpen(false);
        setTruncateConfirmation("");
        setTruncatePassword("");
        setTruncateError("");
        setDataVersion((version) => version + 1);
        refreshList();
        return;
      }
      setTruncateError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setTruncateError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setTruncating(false);
      }
    }
  }

  async function handleDrop() {
    if (!selected || dropping || truncating || revealing || rotating || creating || duplicating || ticket) {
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
    setDropRefused(null);
    try {
      const result = await dropPostgresDatabase(db, databaseConfirmation, ownerPassword, haveFile, csrf, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      const refusal = result.status === 200 ? null : dropRefusal(result.body.error, isForeign(db, backups?.backups ?? []), backups);
      if (refusal) {
        setDropRefused(refusal);
        // The server knows a newer backup than this page, or another download.
        readBackups();
        return;
      }
      if (result.status === 401) {
        closeDrop();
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
        setDropError(errorMessage(result.body, "Deleting databases is turned off."));
        return;
      }
      if (result.status === 409) {
        setDropError(errorMessage(result.body, noAnswer));
        return;
      }
      if (result.status === 400) {
        setDropError(errorMessage(result.body, "Type the exact database name to confirm"));
        return;
      }
      if (result.status === 404) {
        closeDrop();
        setDropError(gone);
        return;
      }
      if (result.status === 503) {
        closeDrop();
        setDropError(errorMessage(result.body, noAnswer));
        // The database can be gone although its user could not be removed.
        refreshList();
        return;
      }
      if (result.status === 200) {
        closeDrop();
        setDropError("");
        returnToRow("");
        clearSelection();
        refreshList();
        // It can come back from its last backup.
        readBackups();
        return;
      }
      setDropError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDropError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setDropping(false);
      }
    }
  }

  const showReveal = !loadingDetails && !loadingConnection && connectionError === "" && connection?.savedCredentialStatus === "present";
  const showRotate = !loadingDetails && rotationEligible(details);
  const showDuplicate = !loadingDetails && rotationEligible(details);
  const showTruncate = !loadingDetails && details !== null;
  const showDrop = !loadingDetails && details !== null;
  /** Not known without an answer about the backups. */
  const noReturn = backups?.problem === "" ? whyGone(selected ?? "", backups) : null;
  /** The name of what a restore left behind says where it came from, but not that no application uses it. */
  const keptAs = new Map((backups?.kept ?? []).filter(({ what }) => what === "database").map((one) => [one.name, keptWords(one)]));
  const byHand = details?.managed === false;
  const showRestore = !loadingDetails && details !== null && !byHand && backups?.problem === "" && !keptAs.has(selected ?? "");
  /** The backup whose file the owner may have, which is enough to delete the database. */
  const fileOf = dropRefused?.fileOf || ((backups && takenWith(selected ?? "", backups)?.id) ?? "");
  const haveFile = fileOf !== "" && ownFile === fileOf;
  const deleted = backups?.problem === "" ? backups.deleted : [];
  const connectionCopyDisabled = !showReveal || rotating || creating || duplicating || truncating || dropping;
  const mutationBusy = creating || revealing || rotating || duplicating || truncating || dropping || ticket !== null;
  const createDisabled = mutationBusy || items === null || listError !== "";
  const truncateDisabled = mutationBusy;
  const dropDisabled = mutationBusy;

  function openCreateDialog() {
    // The new database opens afterwards, so changes that are not saved come first.
    confirmLeave(() => {
      setCreateError("");
      setCreateOpen(true);
    });
  }

  /** Asks to allow it when it is turned off, and about changes that would be lost. */
  function askToDestroy(kind: "postgres_truncate" | "postgres_drop", opener: HTMLElement, proceed: () => void) {
    confirmLeave(() =>
      permissions.withPermission(kind, opener, () => {
        openerRef.current = opener;
        proceed();
      }),
    );
  }

  function askToRestore(start: RestoreStart, opener: HTMLElement) {
    confirmLeave(() => {
      openerRef.current = opener;
      setRestoreFrom(start);
      readBackups();
    });
  }

  // One sentence and one button for the open database, whatever part of it did not load.
  const openError = detailsError || connectionError;

  function openLimit(opener: HTMLElement) {
    openerRef.current = opener;
    setLimitError("");
    setLimitOpen(true);
  }

  const createButton = (
    <button
      ref={createButtonRef}
      type="button"
      className={selected ? "text-button quiet-button strip-create" : "primary-button"}
      disabled={createDisabled}
      onClick={openCreateDialog}
    >
      {selected ? <Icon name="add" size={16} /> : null}
      Create database
    </button>
  );
  const ticketCard = ticket ? (
    <div className="browse-ticket">
      <CredentialTicket
        kind="postgres"
        credential={{
          ...ticket,
          directUrl: ticket.directUrl && inForm(ticket.directUrl, urlForm),
          pooledUrl: ticket.pooledUrl && inForm(ticket.pooledUrl, urlForm),
        }}
        urlChoice={(onLineCopied) => (
          <UrlFormChoice
            value={urlForm}
            pooled={Boolean(ticket.pooledUrl)}
            onChange={chooseUrlForm}
            onLineCopied={onLineCopied}
            onSelectArticle={onSelectArticle}
          />
        )}
        rotateWarning={ticketRotateWarning}
        notice={revealError}
        onDismiss={dismissTicket}
        onElsewhere={() => onOpenSettings("postgres")}
        onContainer={() => onSelectArticle("postgres-connect", headingPlace("Where does the application run?"))}
      />
    </div>
  ) : null;

  return (
    <article className="databases-page browse-page">
      {selected ? (
        <>
          <h1 className="visually-hidden">Databases</h1>
          <ItemStrip
            label="Databases"
            back="All databases"
            names={(items ?? []).flatMap((item) => item.name ?? [])}
            selected={selected}
            onBack={() => confirmLeave(backToDatabases)}
            onSelect={(name) => confirmLeave(() => openDetails(name))}
          >
            {createButton}
          </ItemStrip>
        </>
      ) : (
        <header className="page-header">
          <div className="page-header-row">
            <div className="page-header-copy">
              <h1>Databases</h1>
              <p>Each project database has its own user, password and connection URLs.</p>
            </div>
            {createButton}
          </div>
        </header>
      )}
      {duplicateProgress ? (
        <p className="progress-note" role="status">
          <Icon name="spinner" size={16} className="spinner" />
          Duplicating database. Operation <span className="identifier">{displayText(duplicateProgress.id)}</span>.
        </p>
      ) : null}
      {!duplicateOpen && duplicateError ? (
        <p className="form-warning" role="alert">
          {duplicateError}
        </p>
      ) : null}
      {permissions.dialog}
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
      {limitOpen && details ? (
        <ConnectionLimitDialog
          user={details.owner ?? ""}
          limit={details.connection_limit ?? null}
          used={details.owner_connections ?? 0}
          error={limitError}
          submitting={limiting}
          returnFocusRef={openerRef}
          onCancel={() => {
            setLimitOpen(false);
            setLimitError("");
          }}
          onSubmit={(limit) => void handleLimit(limit)}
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
          gone={noReturn}
          confirmation={dropConfirmation}
          password={dropPassword}
          error={dropError}
          submitting={dropping}
          returnFocusRef={openerRef}
          asksForFile={fileOf !== ""}
          fileAt={backups?.backups.find(({ id }) => id === fileOf)?.made_at ?? ""}
          haveFile={haveFile}
          refusal={dropRefused}
          onHaveFileChange={(have) => setOwnFile(have ? fileOf : "")}
          onOpenBackups={() => onNavigate("backups")}
          onConfirmationChange={setDropConfirmation}
          onPasswordChange={setDropPassword}
          onCancel={() => {
            if (dropping) {
              return;
            }
            closeDrop();
            setDropError("");
          }}
          onConfirm={() => void handleDrop()}
        />
      ) : null}
      {restoreFrom && backups ? (
        <RestoreDialog
          now={backups}
          start={restoreFrom}
          csrf={csrf}
          go={{ onNavigate, onOpenUpdates, onSelectArticle, onSelectDatabase: openDetails }}
          returnFocusRef={openerRef}
          // That page shows how it goes on.
          onStarted={() => onNavigate("backups")}
          onOutdated={readBackups}
          onCancel={() => setRestoreFrom(null)}
        />
      ) : null}
      {selected ? (
        <section ref={inspectorRef} className="open-item db-open" aria-label="Database details" aria-busy={loadingDetails || loadingConnection} tabIndex={-1}>
          <header className="open-head">
            <div className="open-title">
              <h2 className="identifier">
                <NameText value={selected} />
              </h2>
              <p className="muted-copy open-about meta-line" role={loadingDetails ? "status" : undefined}>
                {details ? (
                  <>
                    {keptAs.has(selected) ? <span>{keptAs.get(selected)}</span> : null}
                    <span>{details.size ? formatPostgresSize(details.size) : sizeUnknown}</span>
                    <OpenConnections details={details} />
                  </>
                ) : loadingDetails ? (
                  "Loading details."
                ) : null}
              </p>
            </div>
            {showReveal || showRotate || showDuplicate || showRestore ? (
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
                      const opener = event.currentTarget;
                      confirmLeave(() => {
                        openerRef.current = opener;
                        setDuplicateError("");
                        setDuplicateOpen(true);
                      });
                    }}
                  >
                    <Icon name="duplicate" size={16} />
                    Duplicate
                  </button>
                ) : null}
                {showRestore ? (
                  <button
                    type="button"
                    className="text-button"
                    disabled={mutationBusy}
                    onClick={(event) => askToRestore({ database: selected }, event.currentTarget)}
                  >
                    <Icon name="history" size={16} />
                    Restore from a backup
                  </button>
                ) : null}
              </div>
            ) : null}
          </header>
          {openError ? <LoadProblem text={openError} onRetry={() => loadOpenAgain(selected)} /> : null}
          {details && byHand ? (
            <MadeByHand
              details={details}
              busy={loadingDetails}
              onCheck={() => {
                loadOpenAgain(selected);
                // The list names it as made by hand, too.
                refreshList();
              }}
              onSelectArticle={onSelectArticle}
            />
          ) : null}
          {details && allInUse(details) && !byHand ? (
            <p className="form-warning">
              All {details.connection_limit} connections of the user {displayText(details.owner ?? "")} are in use, so PostgreSQL refuses new ones.{" "}
              <button type="button" className="doc-link" disabled={mutationBusy} onClick={(event) => openLimit(event.currentTarget)}>
                Change the limit
              </button>
            </p>
          ) : null}
          {ticketCard}
          {loadingConnection ? (
            <p className="visually-hidden" role="status">
              Loading connection.
            </p>
          ) : null}
          {connection ? (
            <ConnectionFacts
              urls={connection}
              copyDisabled={connectionCopyDisabled}
              copyBusy={copying || revealing}
              copied={copiedUrl}
              rotatable={showRotate}
              form={urlForm}
              onForm={chooseUrlForm}
              onLineCopied={() => setCopiedUrl(null)}
              onSelectArticle={onSelectArticle}
              onElsewhere={() => onOpenSettings("postgres")}
              onCopy={(kind, button) => {
                openerRef.current = button;
                void handleCopyUrl(kind);
              }}
            />
          ) : null}
          {revealError && !ticket ? (
            <p key={revealError} ref={showProblem} className="form-warning" role="alert">
              {revealError}
              {revealError === outdated && showRotate ? (
                <>
                  {" "}
                  <button
                    type="button"
                    className="doc-link"
                    disabled={mutationBusy}
                    onClick={(event) => {
                      openerRef.current = event.currentTarget;
                      setRotateError("");
                      setRotateOpen(true);
                    }}
                  >
                    Rotate now
                  </button>
                </>
              ) : null}
            </p>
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
          {details || loadingDetails ? (
            <details className="open-more">
              <summary>
                <Icon name="chevron-right" size={16} />
                Settings, extensions and data removal
              </summary>
              {details ? (
                <div>
                  <section aria-label="Settings">
                    <h3>Settings</h3>
                    <DetailsFacts details={details} onLimit={mutationBusy || byHand ? undefined : openLimit} />
                  </section>
                  <section aria-label="Extensions">
                    <h3>Extensions</h3>
                    <DatabaseExtensions key={selected} db={selected} onNavigate={onNavigate} />
                  </section>
                  <section aria-label="Remove data">
                    <h3>Remove data</h3>
                    {showTruncate || showDrop ? (
                      <div className="danger-zone">
                        {showTruncate ? (
                          <DangerRow
                            title="Empty every table"
                            refused={byHand ? noRights : ""}
                            text="The tables stay; all their rows are gone."
                            label="Empty tables"
                            allowed={permissions.state("postgres_truncate") !== "server-off"}
                            disabled={truncateDisabled}
                            onClick={(opener) =>
                              askToDestroy("postgres_truncate", opener, () => {
                                setTruncateError("");
                                setTruncateOpen(true);
                              })
                            }
                          />
                        ) : null}
                        {showDrop && keptAs.has(selected) ? (
                          <div className="danger-zone-row">
                            <div>
                              <h4>Delete this database</h4>
                              <p>A restore left it behind. It is deleted on the page Backup and restore, under Kept from a restore.</p>
                            </div>
                            <button type="button" className="text-button" onClick={() => onNavigate("backups")}>
                              Open Backup and restore
                            </button>
                          </div>
                        ) : showDrop ? (
                          <DangerRow
                            title="Delete this database"
                            refused={byHand ? noRights : ""}
                            text={[
                              noReturn === "" ? "For 30 days you can bring it back on the page Backup and restore." : noReturn,
                              "Needs a backup from the last 24 hours that passed its restore test, and a copy of it outside this server. A download counts, and so does a copy that Redgres sent.",
                            ]
                              .filter(Boolean)
                              .join(" ")}
                            label="Delete database"
                            allowed={permissions.state("postgres_drop") !== "server-off"}
                            disabled={dropDisabled}
                            onClick={(opener) =>
                              askToDestroy("postgres_drop", opener, () => {
                                setDropError("");
                                setDropOpen(true);
                                readBackups();
                              })
                            }
                          />
                        ) : null}
                      </div>
                    ) : null}
                  </section>
                </div>
              ) : null}
            </details>
          ) : null}
          <TableBrowser
            key={selected}
            csrf={csrf}
            db={selected}
            busy={mutationBusy}
            refreshKey={dataVersion}
            toldAbove={openError !== "" || (byHand && !details?.size)}
            permissions={permissions}
            owner={details?.owner ?? ""}
            onSelectArticle={onSelectArticle}
          />
        </section>
      ) : (
        <>
          {ticketCard}
          <div ref={paneRef} className="browse" tabIndex={-1}>
            {listError ? (
              <LoadProblem text={listError} onRetry={loadListAgain} />
            ) : items === null ? (
              <>
                <p className="visually-hidden">Loading databases.</p>
                <ListPlaceholder />
              </>
            ) : items.length === 0 ? (
              <div className="empty-state">
                <EngineMark service="postgres" size={32} />
                <h2>No project databases yet.</h2>
                <p className="muted-copy">Create one and Redgres sets up its user, its password and the connection URL for your app.</p>
                <button type="button" className="doc-link" onClick={() => onSelectArticle(moveInArticle)}>
                  Bring a database from another server
                </button>
              </div>
            ) : (
              <>
                <div className="browse-head" aria-hidden="true">
                  <span>Name</span>
                  <span>User</span>
                  <span className="browse-number">Size</span>
                  <span className="browse-number">Open connections</span>
                </div>
                <ul className="browse-list" aria-label="Databases">
                  {items.map((item) =>
                    item.name ? <DatabaseRow key={item.name} item={item} measuring={measuring} kept={keptAs.get(item.name)} onOpen={openDetails} /> : null,
                  )}
                </ul>
              </>
            )}
            {truncated && items ? <p className="form-warning">Only the first 500 databases are listed.</p> : null}
            {items && deleted.length > 0 ? (
              <p className="browse-below">
                <button
                  type="button"
                  className="link-button"
                  onClick={(event) => askToRestore(deleted.length === 1 ? { database: deleted[0].name } : {}, event.currentTarget)}
                >
                  Deleted one by mistake?
                </button>
              </p>
            ) : null}
          </div>
        </>
      )}
    </article>
  );
}

type DatabaseRowProps = {
  item: DatabaseListItem;
  measuring: boolean;
  /** For what a restore left behind: where it came from. */
  kept: string | undefined;
  onOpen: (name: string) => void;
};

function DatabaseRow({ item, measuring, kept, onOpen }: DatabaseRowProps) {
  const name = item.name ?? "";
  return (
    <li>
      <button type="button" className="browse-row" data-row={name} onClick={() => onOpen(name)}>
        <span className="browse-row-name">
          <span className="identifier">
            <NameText value={name} />
          </span>
          {kept ? (
            <span className="browse-row-kept"> {kept}</span>
          ) : item.managed === false ? (
            <span className="browse-row-kept"> Made by hand{item.size || measuring ? "" : ", closed to Redgres"}</span>
          ) : null}
        </span>{" "}
        <span className="browse-row-about meta-line">
          <span className="identifier">
            <NameText value={item.owner ?? ""} />
          </span>{" "}
          <span className="browse-number metric">{item.size ? formatPostgresSize(item.size) : measuring ? sizeMeasured : sizeUnknown}</span>{" "}
          <span className="browse-number metric">
            {item.connection_count ?? ""}
            {item.connection_count == null ? null : <span className="db-unit"> {item.connection_count === 1 ? "connection" : "connections"}</span>}
          </span>
        </span>
      </button>
    </li>
  );
}

function DangerRow({
  title,
  text,
  refused = "",
  label,
  allowed,
  disabled,
  onClick,
}: {
  title: string;
  text: string;
  /** Why it does not work with this database. */
  refused?: string;
  label: string;
  /** False when an environment variable on the server forbids it. */
  allowed: boolean;
  disabled: boolean;
  onClick: (opener: HTMLElement) => void;
}) {
  return (
    <div className="danger-zone-row">
      <div>
        <h4>{title}</h4>
        <p>{refused || (allowed ? text : "This server does not allow it.")}</p>
      </div>
      <button type="button" className="danger-button" disabled={disabled || !allowed || refused !== ""} onClick={(event) => onClick(event.currentTarget)}>
        {label}
      </button>
    </div>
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

function ConnectionFacts({
  urls,
  copyDisabled,
  copyBusy,
  copied,
  rotatable,
  form,
  onForm,
  onLineCopied,
  onSelectArticle,
  onElsewhere,
  onCopy,
}: {
  urls: ConnectionUrls;
  copyDisabled: boolean;
  copyBusy: boolean;
  copied: UrlKind | null;
  /** A new password can be made, and saved this time. */
  rotatable: boolean;
  form: UrlForm;
  onForm: (form: UrlForm) => void;
  onLineCopied: () => void;
  onSelectArticle: (id: string, place?: string) => void;
  onElsewhere: () => void;
  onCopy: (kind: UrlKind, button: HTMLButtonElement) => void;
}) {
  const directUrl = urls.maskedDirectUrl;
  const pooledUrl = urls.maskedPooledUrl;
  if (!directUrl && !pooledUrl) {
    return urls.savedCredentialStatus === "missing" ? (
      <p className="muted-copy db-connect-missing">
        Redgres has no saved password for this database, so it cannot show the connection URLs.
        {rotatable ? " Rotate makes a new password and saves it." : ""}
      </p>
    ) : null;
  }
  return (
    <div className="db-connect">
      <dl>
        {directUrl ? (
          <ConnectionRow
            label="Direct URL"
            about="For migrations and long sessions"
            url={inForm(directUrl, form)}
            copy={{
              disabled: copyDisabled,
              busy: copyBusy,
              copied: copied === "direct",
              onCopy: (button) => onCopy("direct", button),
            }}
          />
        ) : null}
        {pooledUrl ? (
          <ConnectionRow
            label="Pooled URL"
            about="For short web app requests"
            url={inForm(pooledUrl, form)}
            copy={{
              disabled: copyDisabled,
              busy: copyBusy,
              copied: copied === "pooled",
              onCopy: (button) => onCopy("pooled", button),
            }}
          />
        ) : null}
      </dl>
      <UrlFormChoice value={form} pooled={Boolean(pooledUrl)} onChange={onForm} onLineCopied={onLineCopied} onSelectArticle={onSelectArticle} />
      <p className="muted-copy">{directUrl && pooledUrl ? "A copied URL contains the real password." : "The copied URL contains the real password."}</p>
      <UrlReachNote
        engine="postgres"
        count={directUrl && pooledUrl ? 2 : 1}
        reach={urls.reach}
        onElsewhere={onElsewhere}
        onContainer={() => onSelectArticle("postgres-connect", headingPlace("Where does the application run?"))}
      />
      {copied ? (
        <p className="visually-hidden" role="status">
          {copied === "direct" ? "Direct URL" : "Pooled URL"} copied.
        </p>
      ) : null}
    </div>
  );
}

/** With a limit it says how near the user is to it, over all its databases. */
function OpenConnections({ details }: { details: DatabaseDetails }) {
  const { connection_count: open, connection_limit: limit, owner_connections: used } = details;
  if (limit != null && used != null) {
    return (
      <span>
        {used} of {limit} connections in use
      </span>
    );
  }
  return open == null ? null : (
    <span>
      {open} open {open === 1 ? "connection" : "connections"}
    </span>
  );
}

function allInUse({ connection_limit: limit, owner_connections: used }: DatabaseDetails): boolean {
  return limit != null && used != null && used >= limit;
}

function DetailsFacts({ details, onLimit }: { details: DatabaseDetails; onLimit: ((opener: HTMLElement) => void) | undefined }) {
  return (
    <dl className="fact-list">
      <Fact label="User" value={details.owner ?? "—"} kind="identifier" />
      {details.connection_limit === undefined ? null : (
        <div>
          <dt>Connections at most</dt>
          <dd className="db-limit">
            <span className={details.connection_limit === null ? undefined : "metric"}>{details.connection_limit ?? "No limit"}</span>{" "}
            {onLimit ? (
              <button type="button" className="link-button" aria-label="Change the connection limit" onClick={(event) => onLimit(event.currentTarget)}>
                Change
              </button>
            ) : null}
          </dd>
        </div>
      )}
      <Fact label="Saved credential" value={savedCredentialCopy(details.saved_credential?.status)} />
      <Fact label="Collation" value={details.collation ?? "—"} kind="identifier" />
      <Fact label="Character type" value={details.ctype ?? "—"} kind="identifier" />
      <Fact label="Anyone can connect" value={yesNo(details.security?.public_can_connect)} />
      <Fact label="User is superuser" value={yesNo(details.security?.owner_is_superuser)} />
      <Fact label="User can log in" value={yesNo(details.security?.owner_can_login)} />
      <Fact label="User can create databases" value={yesNo(details.security?.owner_createdb)} />
      <Fact label="User can create roles" value={yesNo(details.security?.owner_createrole)} />
      <Fact label="User can replicate" value={yesNo(details.security?.owner_replication)} />
    </dl>
  );
}

function Fact({ label, value, kind }: { label: string; value: string; kind?: "identifier" | "metric" }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd className={kind === "identifier" ? "identifier" : kind === "metric" ? "metric" : undefined}>
        {kind === "identifier" ? <NameText value={value} /> : value}
      </dd>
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
