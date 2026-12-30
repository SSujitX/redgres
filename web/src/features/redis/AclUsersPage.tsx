import { memo, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { loadMessage, noAnswer, rotationUnanswered, sessionExpired } from "../../api/client";
import { urlReach } from "../../api/postgresAccess";
import {
  createRedisUser,
  deleteRedisUser,
  disableRedisUser,
  enableRedisUser,
  errorMessage,
  fetchRedisUser,
  fetchRedisUserConnection,
  fetchRedisUsers,
  patchRedisUser,
  revealRedisUser,
  rotateRedisUser,
  type RedisAclPreset,
  type RedisAclQueueKind,
  type RedisAclUserListItem,
} from "../../api/redis";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Icon, { EngineMark } from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import NameText from "../../components/NameText";
import { confirmLeave } from "../../components/leaveGuard";
import ItemStrip from "../../components/ItemStrip";
import { useInspectorFocus } from "../../components/useInspectorFocus";
import { returnFocus } from "../../hooks/useFocusTrap";
import { copyRefused, copyText, copyTextFromPromise } from "../../text/copyText";
import { countOf, formatCount } from "../../text/formatCount";
import { headingPlace } from "../docs/places";
import CreateAclUserForm from "./CreateAclUserForm";
import CredentialTicket, { type ShownCredential } from "./CredentialTicket";
import DeleteAclUserDialog from "./DeleteAclUserDialog";
import EditPermissionsDialog, { type PermissionChange } from "./EditPermissionsDialog";
import HowToConnect, { ConnectSkeleton, type Connection, type CopiedUrl } from "./HowToConnect";
import { CommandList, Commands, KeyReach, presetLabel, presetPurpose, PRESETS, QUEUE_KINDS } from "./permissions";
import RefusedLately from "./RefusedLately";
import RotatePasswordDialog from "./RotatePasswordDialog";
import { DeleteKeysRow, StoredKeys, useUserKeys } from "./UserKeys";

const notConfigured = "Redis is not set up.";
const emptyUsers = "No ACL users yet.";
/** A list that is longer than this can be searched. */
const searchFrom = 20;
/** From here on the browser skips the rows that nobody sees. */
const longList = 500;
const gone = "This user no longer exists in Redis.";
const listMissing = "the ACL users cannot be listed";
const detailMissing = "this user cannot be shown";
const urlMissing = "the connection URL cannot be shown";
const copyBlocked = `${copyRefused} Use the copy buttons below.`;
const protectedCopy = "This Redis user is protected.";
const notSavedCopy = "Redis has no ACL file, so this change is lost when Redis restarts.";
const notEndedCopy = "Redis did not end the connections that are open. They go on until the application closes them.";
const limitedCopy = "Redgres cannot model these rules exactly, so this page may not show everything this user can do.";

type ListUser = {
  username: string;
  enabled: boolean;
  key_pattern: string;
  preset: string;
  protected: boolean;
  limited: boolean;
};

type DetailUser = ListUser & {
  queue_kind: string;
  commands: string[];
  categories: string[];
  channels: string[];
  byHand: string[];
};

type ListView =
  | { kind: "loading" }
  | { kind: "session_expired" }
  | { kind: "not_configured" }
  | { kind: "error"; copy: string }
  /** `q` is what was searched, and `next` is where the users begin that are not loaded yet. */
  | { kind: "ok"; users: ListUser[]; total: number; q: string; next: string };

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function refusedCopy(reason: string | undefined, missing: string): string {
  switch (reason) {
    case "auth_failed":
      return `Redis did not accept the password of Redgres, so ${missing}.`;
    case "permission_denied":
      return `Redis does not let Redgres read its users, so ${missing}.`;
    case "starting":
      return `Redis is starting and reads its data, so ${missing}. Try again in a moment.`;
    case "wrong_version":
      return `Another version of Redis runs than Redgres expects, so ${missing}.`;
    case "too_many_connections":
      return `All connections of Redis are in use, so ${missing}.`;
    case "busy":
      return `Redis is busy with the script of one application, so ${missing}.`;
    case "other_program":
      return `Another program of this server has the port of Redis, so ${missing}. Overview says which account it runs as.`;
    case undefined:
    case "unreachable":
      return `Redis did not answer, so ${missing}.`;
    default:
      // From a later version, while this page stayed open.
      return `Redis does not work as it should, so ${missing}. Load this page again to see why.`;
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (value == null || typeof value !== "object") {
    return null;
  }
  return value as Record<string, unknown>;
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? value : "";
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) {
    return [];
  }
  return value.filter((item): item is string => typeof item === "string");
}

function parseListUser(raw: unknown): ListUser | null {
  const record = asRecord(raw);
  if (!record) {
    return null;
  }
  const username = stringField(record, "username");
  if (username === "") {
    return null;
  }
  return {
    username,
    enabled: record.enabled === true,
    key_pattern: stringField(record, "key_pattern"),
    preset: stringField(record, "preset"),
    protected: record.protected === true,
    limited: record.rule_fidelity === "limited",
  };
}

function listUsers(items: RedisAclUserListItem[]): ListUser[] {
  return items.flatMap((item) => {
    const parsed = parseListUser(item);
    return parsed ? [parsed] : [];
  });
}

function parseDetailUser(raw: unknown): DetailUser | null {
  const record = asRecord(raw);
  const base = parseListUser(raw);
  if (!record || !base) {
    return null;
  }
  return {
    ...base,
    queue_kind: stringField(record, "queue_kind"),
    commands: stringList(record.commands),
    categories: stringList(record.categories),
    channels: stringList(record.channels),
    byHand: stringList(record.by_hand),
  };
}

function IsolatedId({ value }: { value: string }) {
  return (
    <span className="bidi-isolate identifier">
      <NameText value={value} />
    </span>
  );
}

function namedPreset(value: string): RedisAclPreset {
  return PRESETS.find((option) => option.value === value)?.value ?? "custom";
}

/**
 * What a refused command is added to. An application that does more than its cache or its queue may do needs the
 * preset for applications, because the next command would be refused then. Any other user gets the one command only.
 */
function presetWith(user: ListUser): RedisAclPreset {
  return user.preset === "cache-read-write" || user.preset === "queue-worker" ? "app" : "custom";
}

function namedQueueKind(value: string): RedisAclQueueKind {
  if (value === "streams" || value === "sorted-sets" || value === "lists") {
    return value;
  }
  return "lists";
}

function parseCredential(raw: unknown): ShownCredential | null {
  const record = asRecord(raw);
  if (!record) {
    return null;
  }
  const username = stringField(record, "username");
  const password = stringField(record, "password");
  if (username === "" || password === "") {
    return null;
  }
  const oneTime = record.one_time === true;
  const urls = asRecord(record.urls);
  const url = urls ? stringField(urls, "primary") : "";
  if (url === "") {
    return { username, password, oneTime };
  }
  const containersUrl = (urls && stringField(urls, "containers")) || undefined;
  return { username, password, oneTime, url, containersUrl, reach: urlReach(urls?.reach) };
}

/** How many open connections a change ended. Without a number Redis did not do it. */
function endedText(count: number | undefined): string {
  if (count === undefined) {
    return notEndedCopy;
  }
  return count === 0 ? "" : `${countOf(count, "open connection was", "open connections were")} ended.`;
}

function urlFor(credential: ShownCredential, which: CopiedUrl): string | undefined {
  return which === "containers" ? credential.containersUrl : credential.url;
}

type AclUsersPageProps = {
  csrf: string;
  focusUsername?: string | null;
  focusNonce?: number;
  /** Which user is open now, for the way back. */
  onOpened?: (username: string | null) => void;
  /** Opens the Keys page at the group a user may use. */
  onShowKeys?: (prefix: string) => void;
  onSelectArticle?: (id: string, place?: string) => void;
};

export default function AclUsersPage({ csrf, focusUsername = null, focusNonce = 0, onOpened, onShowKeys, onSelectArticle = () => {} }: AclUsersPageProps) {
  const [list, setList] = useState<ListView>({ kind: "loading" });
  const [searchText, setSearchText] = useState("");
  const [loadingMore, setLoadingMore] = useState(false);
  const [moreError, setMoreError] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [detail, setDetail] = useState<DetailUser | null>(null);
  const [detailError, setDetailError] = useState("");
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [connection, setConnection] = useState<Connection | null>(null);
  const [connectionError, setConnectionError] = useState("");
  const [loadingConnection, setLoadingConnection] = useState(false);
  const [revealing, setRevealing] = useState(false);
  const [copying, setCopying] = useState(false);
  const [copied, setCopied] = useState<CopiedUrl | null>(null);
  const [revealError, setRevealError] = useState("");
  const [ticket, setTicket] = useState<ShownCredential | null>(null);
  const [ticketRotated, setTicketRotated] = useState(false);
  const [pendingInspect, setPendingInspect] = useState<string | null>(null);
  const [toggling, setToggling] = useState(false);
  const [actionError, setActionError] = useState("");
  /** What Disable or Rotate did to the connections that were open. */
  const [ended, setEnded] = useState("");
  /** The user whose last change Redis will forget, so the warning stays with that change. */
  const [notSaved, setNotSaved] = useState<string | null>(null);
  const [rotateOpen, setRotateOpen] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [rotateError, setRotateError] = useState("");
  const [editOpen, setEditOpen] = useState(false);
  /** The command that Redis refused and that the dialog adds. Null when it opened by its own button. */
  const [allowing, setAllowing] = useState<{ command: string; commands: string[] } | null>(null);
  const [editing, setEditing] = useState(false);
  const [editError, setEditError] = useState("");
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  const [deleteConfirmation, setDeleteConfirmation] = useState("");
  const [deletePassword, setDeletePassword] = useState("");
  const selectionAbort = useRef<AbortController | null>(null);
  const listAbort = useRef<AbortController | null>(null);
  const toggleAbort = useRef<AbortController | null>(null);
  const revealAbort = useRef<AbortController | null>(null);
  const connectionAbort = useRef<AbortController | null>(null);
  const rotateAbort = useRef<AbortController | null>(null);
  const editAbort = useRef<AbortController | null>(null);
  const deleteAbort = useRef<AbortController | null>(null);
  const inspectorRef = useRef<HTMLElement | null>(null);
  const browserRef = useRef<HTMLDivElement | null>(null);
  const createRef = useRef<HTMLButtonElement | null>(null);
  /** What opened the question about a new password: the button, or the word in the note. */
  const rotateOpener = useRef<HTMLButtonElement | null>(null);
  /** What opened the ticket, which gets the focus back. */
  const ticketOpener = useRef<HTMLButtonElement | null>(null);
  const focusAfterTicket = useRef(false);
  /** What opened the permissions: their button, or Allow beside a refused command. */
  const editOpener = useRef<HTMLButtonElement | null>(null);
  /** Whether the last user had a URL for containers. The next one takes the same place then while it loads. */
  const hadContainers = useRef(true);
  const deleteRef = useRef<HTMLButtonElement | null>(null);
  const returnToRow = useInspectorFocus(selected, browserRef, inspectorRef);
  // One function for all draws, so that a letter in the search does not draw thousands of rows again.
  const rowPressed = useRef<(username: string) => void>(() => {});
  const openFromRow = useCallback((username: string) => rowPressed.current(username), []);
  useEffect(() => {
    rowPressed.current = (username) => confirmLeave(() => openDetails(username));
  });

  useEffect(() => {
    if (ticket === null && focusAfterTicket.current) {
      focusAfterTicket.current = false;
      returnFocus(ticketOpener.current?.isConnected ? ticketOpener.current : inspectorRef.current);
    }
  }, [ticket]);

  // A result that removes the focused control must not leave focus on <body>.
  useEffect(() => {
    if (detailError && document.activeElement === document.body) {
      inspectorRef.current?.focus();
    }
  }, [detailError]);

  function applyListResult(result: Awaited<ReturnType<typeof fetchRedisUsers>>, q: string) {
    if (result.status === 401) {
      clearTicket();
      setCreateOpen(false);
      setRotateOpen(false);
      setEditOpen(false);
      setEditError("");
      setDeleteOpen(false);
      setDeleteError("");
      setDeleteConfirmation("");
      setDeletePassword("");
      setList({ kind: "session_expired" });
      return;
    }
    if (result.status === 200 && result.body.state === "not_configured") {
      setList({ kind: "not_configured" });
      return;
    }
    if (result.status === 200 && result.body.state === "unavailable") {
      setList({ kind: "error", copy: refusedCopy(result.body.reason, listMissing) });
      return;
    }
    if (result.status === 200 && result.body.state === "ok" && Array.isArray(result.body.users)) {
      const users = listUsers(result.body.users);
      setList({
        kind: "ok",
        users,
        total: result.body.total ?? users.length,
        q,
        next: result.body.next_cursor ?? "",
      });
      return;
    }
    setList({ kind: "error", copy: loadMessage(result, listMissing) });
  }

  async function requestList(q = list.kind === "ok" ? list.q : "") {
    listAbort.current?.abort();
    const controller = new AbortController();
    listAbort.current = controller;
    setLoadingMore(false);
    setMoreError("");
    try {
      const result = await fetchRedisUsers({ q }, { signal: controller.signal });
      if (!controller.signal.aborted) {
        applyListResult(result, q);
      }
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setList({ kind: "error", copy: loadMessage(null, listMissing) });
    }
  }

  /** What is on the page stays, also when the next page does not come. */
  async function requestMore() {
    if (list.kind !== "ok" || loadingMore) {
      return;
    }
    listAbort.current?.abort();
    const controller = new AbortController();
    listAbort.current = controller;
    setLoadingMore(true);
    setMoreError("");
    let problem = "";
    try {
      const result = await fetchRedisUsers({ q: list.q, cursor: list.next }, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && result.body.state === "ok" && Array.isArray(result.body.users)) {
        const users = listUsers(result.body.users);
        const { total, next_cursor: next } = result.body;
        setList((current) =>
          current.kind === "ok"
            ? {
                ...current,
                users: [...current.users, ...users],
                total: total ?? current.total,
                next: next ?? "",
              }
            : current,
        );
      } else if (result.status === 401) {
        applyListResult(result, list.q);
      } else {
        problem = result.body.state === "unavailable" ? refusedCopy(result.body.reason, listMissing) : loadMessage(result, listMissing);
      }
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      problem = loadMessage(null, listMissing);
    }
    setMoreError(problem);
    setLoadingMore(false);
  }

  function search(q: string) {
    if (list.kind === "ok" && q !== list.q) {
      void requestList(q);
    }
  }

  useEffect(() => {
    void requestList();
    return () => {
      listAbort.current?.abort();
      selectionAbort.current?.abort();
      toggleAbort.current?.abort();
      revealAbort.current?.abort();
      connectionAbort.current?.abort();
      rotateAbort.current?.abort();
      editAbort.current?.abort();
      deleteAbort.current?.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the page opens
  }, []);

  function clearTicket() {
    setTicket(null);
    setTicketRotated(false);
    setPendingInspect(null);
  }

  /** The connection of the user that was open, and what was said about it. */
  function clearConnection() {
    revealAbort.current?.abort();
    connectionAbort.current?.abort();
    setConnection(null);
    setConnectionError("");
    setLoadingConnection(false);
    setRevealing(false);
    setCopying(false);
    setCopied(null);
    setRevealError("");
  }

  function openDetails(username: string) {
    clearTicket();
    clearConnection();
    selectionAbort.current?.abort();
    toggleAbort.current?.abort();
    rotateAbort.current?.abort();
    editAbort.current?.abort();
    deleteAbort.current?.abort();
    const controller = new AbortController();
    selectionAbort.current = controller;
    setSelected(username);
    onOpened?.(username);
    setDetail(null);
    setDetailError("");
    setActionError("");
    setEnded("");
    setToggling(false);
    setRotateOpen(false);
    setRotating(false);
    setRotateError("");
    setEditOpen(false);
    setEditing(false);
    setEditError("");
    setDeleteOpen(false);
    setDeleting(false);
    setDeleteError("");
    setDeleteConfirmation("");
    setDeletePassword("");
    setLoadingDetail(true);
    setLoadingConnection(true);
    void loadDetail(username, controller);
    void loadConnection(username);
  }

  /** The user that is open stays as it is meanwhile. */
  function loadConnectionAgain() {
    if (selected) {
      setConnectionError("");
      setLoadingConnection(true);
      void loadConnection(selected);
    }
  }

  useEffect(() => {
    if (!focusUsername) {
      return;
    }
    openDetails(focusUsername);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- a press on another page opens it, also the same one again
  }, [focusUsername, focusNonce]);

  function backToUsers() {
    returnToRow(selected);
    clearTicket();
    clearSelection();
  }

  function clearSelection() {
    clearConnection();
    selectionAbort.current?.abort();
    toggleAbort.current?.abort();
    rotateAbort.current?.abort();
    editAbort.current?.abort();
    deleteAbort.current?.abort();
    setSelected(null);
    onOpened?.(null);
    setDetail(null);
    setDetailError("");
    setActionError("");
    setEnded("");
    setToggling(false);
    setRotateOpen(false);
    setRotating(false);
    setRotateError("");
    setEditOpen(false);
    setEditing(false);
    setEditError("");
    setDeleteOpen(false);
    setDeleting(false);
    setDeleteError("");
    setDeleteConfirmation("");
    setDeletePassword("");
    setLoadingDetail(false);
  }

  async function loadDetail(username: string, controller: AbortController) {
    try {
      const result = await fetchRedisUser(username, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setDetail(null);
        setDetailError(sessionExpired);
        return;
      }
      if (result.status === 404) {
        setDetail(null);
        setDetailError(gone);
        return;
      }
      if (result.status === 200 && result.body.state === "ok") {
        const parsed = parseDetailUser(result.body.user);
        if (parsed && parsed.username === username) {
          setDetail(parsed);
          setDetailError("");
          return;
        }
      }
      if (result.status === 200 && result.body.state === "unavailable") {
        setDetail(null);
        setDetailError(refusedCopy(result.body.reason, detailMissing));
        return;
      }
      setDetail(null);
      setDetailError(loadMessage(result, detailMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDetail(null);
      setDetailError(loadMessage(null, detailMissing));
    } finally {
      if (!controller.signal.aborted) {
        setLoadingDetail(false);
      }
    }
  }

  async function loadConnection(username: string) {
    // An answer from before a rotation must not replace the one after it.
    connectionAbort.current?.abort();
    const controller = new AbortController();
    connectionAbort.current = controller;
    try {
      const result = await fetchRedisUserConnection(username, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200) {
        hadContainers.current = Boolean(result.body.masked_containers_url);
        setConnection({
          username,
          saved: result.body.saved_credential?.status ?? "",
          noVault: result.body.saved_credential?.reason === "not_configured",
          maskedUrl: result.body.masked_url ?? "",
          maskedContainersUrl: result.body.masked_containers_url ?? "",
          reach: urlReach(result.body.reach),
        });
        setConnectionError("");
        return;
      }
      setConnection(null);
      // Nobody connects as a protected user, and what else is wrong with the user stands above.
      setConnectionError([401, 403, 404].includes(result.status) ? "" : loadMessage(result, urlMissing));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setConnection(null);
      setConnectionError(loadMessage(null, urlMissing));
    } finally {
      if (!controller.signal.aborted) {
        setLoadingConnection(false);
      }
    }
  }

  /** The saved credential, or null after it has said why there is none. */
  async function revealCredential(username: string, controller: AbortController): Promise<ShownCredential | null> {
    const result = await revealRedisUser(username, csrf, { signal: controller.signal });
    if (controller.signal.aborted) {
      return null;
    }
    const shown = result.status === 200 ? parseCredential(result.body.credential) : null;
    if (shown) {
      return shown;
    }
    if (result.status === 404) {
      // The user is gone, or has another password by now, which the block says itself.
      setConnection((current) => current && { ...current, saved: "missing", lost: true });
      void loadDetail(username, controller);
      return null;
    }
    setRevealError(result.status === 401 ? sessionExpired : errorMessage(result.body, noAnswer));
    return null;
  }

  const busyElsewhere = toggling || rotating || editing || deleting;
  const keys = useUserKeys(detail && !detail.protected ? detail.username : null);

  async function handleReveal() {
    if (!selected || revealing || busyElsewhere || ticket) {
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
   * Copies the real URL: the password goes to the clipboard and nowhere else. The
   * ticket opens only when the browser refuses the copy.
   */
  async function handleCopyUrl(which: CopiedUrl) {
    if (!selected || copying || revealing || busyElsewhere) {
      return;
    }
    setCopied(null);
    setRevealError("");
    if (ticket) {
      const done = await copyText(urlFor(ticket, which) ?? "");
      setCopied(done ? which : null);
      setRevealError(done ? "" : copyBlocked);
      return;
    }
    revealAbort.current?.abort();
    const controller = new AbortController();
    revealAbort.current = controller;
    setCopying(true);
    let shown: ShownCredential | null = null;
    let answered = false;
    try {
      const done = await copyTextFromPromise(async () => {
        shown = await revealCredential(selected, controller);
        answered = true;
        const url = shown && urlFor(shown, which);
        if (!url) {
          throw new Error("no url to copy");
        }
        return url;
      });
      if (controller.signal.aborted) {
        return;
      }
      if (done) {
        setCopied(which);
      } else {
        setRevealError(copyBlocked);
        setTicket(shown);
      }
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      // Without a credential the reason is on the page already, unless there was no answer.
      if (shown || !answered) {
        setRevealError(noAnswer);
      }
    } finally {
      if (revealAbort.current === controller) {
        setCopying(false);
      }
    }
  }

  function dismissTicket() {
    const name = pendingInspect;
    // A new user takes the focus itself.
    focusAfterTicket.current = name === null;
    clearTicket();
    setRevealError("");
    if (name) {
      openDetails(name);
    }
  }

  async function handleCreate(username: string, keyPattern: string, preset: RedisAclPreset, queueKind?: RedisAclQueueKind, commands?: string[]) {
    setCreating(true);
    setCreateError("");
    try {
      const result = await createRedisUser(username, keyPattern, csrf, preset === "custom" ? { preset, commands: commands ?? [] } : { preset, queueKind });
      if (result.status === 401) {
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setList({ kind: "session_expired" });
        return;
      }
      if (result.status === 201) {
        const shown = parseCredential(result.body.credential);
        if (!shown) {
          setCreateError(errorMessage(result.body, noAnswer));
          return;
        }
        setCreateOpen(false);
        setCreateError("");
        setTicket(shown);
        setNotSaved(result.body.acl_persisted === false ? shown.username : null);
        setPendingInspect(shown.username);
        void requestList();
        return;
      }
      setCreateError(errorMessage(result.body, noAnswer));
    } catch {
      setCreateError(noAnswer);
    } finally {
      setCreating(false);
    }
  }

  async function handleToggleEnabled() {
    if (!detail || detail.protected || list.kind !== "ok" || toggling || deleting) {
      return;
    }
    const username = detail.username;
    const enable = !detail.enabled;
    setToggling(true);
    setActionError("");
    setEnded("");
    toggleAbort.current?.abort();
    const controller = new AbortController();
    toggleAbort.current = controller;
    try {
      const result = enable
        ? await enableRedisUser(username, csrf, { signal: controller.signal })
        : await disableRedisUser(username, csrf, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setList({ kind: "session_expired" });
        return;
      }
      if (result.status === 404) {
        setDetail(null);
        setDetailError(gone);
        return;
      }
      if (result.status === 200) {
        const parsed = parseDetailUser(result.body.user);
        if (parsed && parsed.username === username) {
          setDetail(parsed);
          setEnded(enable ? "" : endedText(result.body.connections_ended));
          setNotSaved(result.body.acl_persisted === false ? username : null);
          setList((current) => {
            if (current.kind !== "ok") {
              return current;
            }
            return {
              ...current,
              users: current.users.map((item) => (item.username === parsed.username ? { ...item, enabled: parsed.enabled } : item)),
            };
          });
          return;
        }
      }
      setActionError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setActionError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setToggling(false);
      }
    }
  }

  async function handleRotate(endConnections: boolean) {
    if (!detail || detail.protected || list.kind !== "ok" || rotating || ticket || deleting) {
      return;
    }
    const username = detail.username;
    // A copy that is still on its way would bring the password that stops working now.
    revealAbort.current?.abort();
    setCopying(false);
    setCopied(null);
    setRotating(true);
    setRotateError("");
    setActionError("");
    setEnded("");
    rotateAbort.current?.abort();
    const controller = new AbortController();
    rotateAbort.current = controller;
    try {
      const result = await rotateRedisUser(username, csrf, endConnections, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setList({ kind: "session_expired" });
        return;
      }
      if (result.status === 404) {
        setRotateOpen(false);
        setDetail(null);
        setDetailError(gone);
        return;
      }
      if (result.status === 403) {
        setRotateError(errorMessage(result.body, protectedCopy));
        return;
      }
      if (result.status === 200) {
        const shown = parseCredential(result.body.credential);
        if (!shown) {
          setRotateError(errorMessage(result.body, rotationUnanswered));
          return;
        }
        setRotateOpen(false);
        setRotateError("");
        ticketOpener.current = rotateOpener.current;
        setTicket(shown);
        setTicketRotated(true);
        setEnded(endConnections ? endedText(result.body.connections_ended) : "");
        setNotSaved(result.body.acl_persisted === false ? username : null);
        void loadConnection(username);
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

  async function handlePatch(change: PermissionChange) {
    if (!detail || detail.protected || list.kind !== "ok" || editing || toggling || rotating || deleting || ticket) {
      return;
    }
    const username = detail.username;
    setEditing(true);
    setEditError("");
    setActionError("");
    editAbort.current?.abort();
    const controller = new AbortController();
    editAbort.current = controller;
    try {
      const result = await patchRedisUser(username, csrf, change, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setList({ kind: "session_expired" });
        return;
      }
      if (result.status === 404) {
        setEditOpen(false);
        setDetail(null);
        setDetailError(gone);
        return;
      }
      if (result.status === 403) {
        setEditError(errorMessage(result.body, protectedCopy));
        return;
      }
      if (result.status === 200) {
        const parsed = parseDetailUser(result.body.user);
        if (parsed && parsed.username === username) {
          setEditOpen(false);
          setEditError("");
          setDetail(parsed);
          setNotSaved(result.body.acl_persisted === false ? username : null);
          setList((current) => {
            if (current.kind !== "ok") {
              return current;
            }
            return {
              ...current,
              users: current.users.map((item) =>
                item.username === parsed.username
                  ? {
                      ...item,
                      enabled: parsed.enabled,
                      key_pattern: parsed.key_pattern,
                      preset: parsed.preset,
                      protected: parsed.protected,
                      limited: parsed.limited,
                    }
                  : item,
              ),
            };
          });
          return;
        }
      }
      if (result.body.error?.fields?.drop_rules && selectionAbort.current) {
        // Somebody added a rule since the page was loaded. The dialog names it and asks for it as well.
        void loadDetail(username, selectionAbort.current);
      }
      setEditError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setEditError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setEditing(false);
      }
    }
  }

  async function handleDelete() {
    if (!detail || detail.protected || list.kind !== "ok" || deleting || toggling || rotating || editing || ticket) {
      return;
    }
    if (deleteConfirmation !== detail.username || deletePassword.length === 0) {
      return;
    }
    const username = detail.username;
    const usernameConfirmation = deleteConfirmation;
    const ownerPassword = deletePassword;
    setDeleting(true);
    setDeleteError("");
    setActionError("");
    deleteAbort.current?.abort();
    const controller = new AbortController();
    deleteAbort.current = controller;
    try {
      const result = await deleteRedisUser(username, csrf, usernameConfirmation, ownerPassword, {
        signal: controller.signal,
      });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 401) {
        deleteAbort.current = null;
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        clearTicket();
        setCreateOpen(false);
        setRotateOpen(false);
        setEditOpen(false);
        setEditError("");
        setList({ kind: "session_expired" });
        return;
      }
      if (result.status === 404) {
        deleteAbort.current = null;
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        setDetail(null);
        setDetailError(gone);
        return;
      }
      if (result.status === 403) {
        if (result.body.error?.code === "reauth_required") {
          setDeleteError(wrongOwnerPassword);
          setDeletePassword("");
          return;
        }
        setDeleteError(errorMessage(result.body, protectedCopy));
        return;
      }
      if (result.status === 200) {
        deleteAbort.current = null;
        setDeleteOpen(false);
        setDeleteError("");
        setDeleteConfirmation("");
        setDeletePassword("");
        returnToRow("");
        clearSelection();
        setNotSaved(result.body.acl_persisted === false ? username : null);
        void requestList();
        return;
      }
      setDeleteError(errorMessage(result.body, noAnswer));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDeleteError(noAnswer);
    } finally {
      if (!controller.signal.aborted) {
        setDeleting(false);
      }
    }
  }

  const listAlert = list.kind === "session_expired" ? sessionExpired : list.kind === "not_configured" ? notConfigured : "";

  const empty = list.kind === "ok" && list.total === 0 && list.q === "";
  const searchable = list.kind === "ok" && (list.total > searchFrom || list.q !== "" || searchText !== "");
  /** Whoever is open stands in the strip also when the list has not come that far. */
  const names = list.kind === "ok" ? list.users.map((item) => item.username) : [];
  if (selected && list.kind === "ok" && (list.next !== "" || list.q !== "") && !names.includes(selected)) {
    names.push(selected);
    names.sort();
  }
  const createdTicket = ticket !== null && pendingInspect !== null;
  // The list already knows most of a user, so opening one does not start blank.
  const shown: ListUser | null = detail ?? (loadingDetail && list.kind === "ok" ? (list.users.find((item) => item.username === selected) ?? null) : null);

  function showTunnel() {
    onSelectArticle("redis-connect", headingPlace("From another machine"));
  }

  function askToEdit(button: HTMLButtonElement, command?: string) {
    if (!detail) {
      return;
    }
    editOpener.current = button;
    setAllowing(command === undefined ? null : { command, commands: [...detail.commands, command] });
    setEditError("");
    setEditOpen(true);
  }

  function askToRotate(button: HTMLButtonElement) {
    rotateOpener.current = button;
    setRotateError("");
    setRotateOpen(true);
  }

  const notSavedAlert = notSaved !== null ? <NotSavedWarning /> : null;
  const ticketCard = ticket ? (
    <div className="browse-ticket">
      {notSavedAlert}
      <CredentialTicket
        credential={ticket}
        rotateWarning={ticketRotated}
        notice={revealError}
        onDismiss={dismissTicket}
        onLeave={clearTicket}
        onElsewhere={showTunnel}
      />
    </div>
  ) : null;

  const createButton = (
    <button
      ref={createRef}
      type="button"
      className={selected ? "text-button quiet-button strip-create" : "primary-button"}
      disabled={ticket !== null || list.kind !== "ok"}
      onClick={() => setCreateOpen(true)}
    >
      {selected ? <Icon name="add" size={16} /> : null}
      Create ACL user
    </button>
  );

  return (
    <article className="acl-page browse-page">
      {selected ? (
        <>
          <h1 className="visually-hidden">ACL users</h1>
          <ItemStrip
            label="ACL users"
            back="All users"
            names={names}
            selected={selected}
            onBack={() => confirmLeave(backToUsers)}
            onSelect={(name) => confirmLeave(() => openDetails(name))}
          >
            {createButton}
          </ItemStrip>
        </>
      ) : (
        <header className="page-header">
          <div className="page-header-row">
            <div className="page-header-copy">
              <h1>ACL users</h1>
              <p>Who can sign in to Redis, which keys they reach, and what they may do there.</p>
            </div>
            {createButton}
          </div>
        </header>
      )}
      {createdTicket ? ticketCard : null}
      {createOpen ? (
        <CreateAclUserForm
          error={createError}
          submitting={creating}
          returnFocusRef={createRef}
          onCancel={() => {
            setCreateOpen(false);
            setCreateError("");
          }}
          onSubmit={(username, keyPattern, preset, queueKind, commands) => void handleCreate(username, keyPattern, preset, queueKind, commands)}
        />
      ) : null}
      {rotateOpen && detail ? (
        <RotatePasswordDialog
          username={detail.username}
          saved={connection ? connection.saved !== "not_available" : null}
          error={rotateError}
          submitting={rotating}
          returnFocusRef={rotateOpener}
          onCancel={() => {
            if (rotating) {
              return;
            }
            setRotateOpen(false);
            setRotateError("");
          }}
          onConfirm={(endConnections) => void handleRotate(endConnections)}
        />
      ) : null}
      {editOpen && detail ? (
        <EditPermissionsDialog
          username={detail.username}
          keyPattern={detail.key_pattern}
          preset={allowing ? presetWith(detail) : namedPreset(detail.preset)}
          queueKind={namedQueueKind(detail.queue_kind)}
          inspectCommands={allowing ? allowing.commands : detail.commands}
          byHand={detail.byHand}
          allow={allowing?.command}
          error={editError}
          submitting={editing}
          returnFocusRef={editOpener}
          onCancel={() => {
            if (editing) {
              return;
            }
            setEditOpen(false);
            setEditError("");
          }}
          onSubmit={(change) => void handlePatch(change)}
        />
      ) : null}
      {deleteOpen && detail ? (
        <DeleteAclUserDialog
          username={detail.username}
          confirmation={deleteConfirmation}
          password={deletePassword}
          error={deleteError}
          submitting={deleting}
          returnFocusRef={deleteRef}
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
          onConfirm={() => void handleDelete()}
        />
      ) : null}
      {selected ? (
        <>
          <section ref={inspectorRef} className="open-item" aria-label="ACL user details" aria-busy={loadingDetail || loadingConnection} tabIndex={-1}>
            <div className="open-head">
              <div className="open-title">
                <h2>
                  <IsolatedId value={selected} />
                </h2>
                {shown ? (
                  <p className="acl-about">
                    {shown.enabled ? <span className="status-ok">Enabled</span> : <span className="not-connected">Disabled</span>}
                    {shown.protected ? <ProtectedMark /> : null}
                  </p>
                ) : null}
              </div>
              {detail && list.kind === "ok" && !detail.protected ? (
                <div className="form-actions">
                  {loadingConnection || connection?.saved === "present" ? (
                    <button
                      type="button"
                      className="text-button"
                      disabled={loadingDetail || busyElsewhere || ticket !== null || connection?.saved !== "present"}
                      aria-disabled={revealing || undefined}
                      onClick={(event) => {
                        ticketOpener.current = event.currentTarget;
                        void handleReveal();
                      }}
                    >
                      <Icon name="eye" size={16} />
                      Reveal
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className="text-button"
                    disabled={loadingDetail || rotating || ticket !== null || editing || deleting || revealing}
                    onClick={(event) => askToRotate(event.currentTarget)}
                  >
                    <Icon name="refresh" size={16} />
                    Rotate
                  </button>
                  <button
                    type="button"
                    className="text-button"
                    disabled={loadingDetail || busyElsewhere || ticket !== null}
                    onClick={(event) => askToEdit(event.currentTarget)}
                  >
                    <Icon name="sliders" size={16} />
                    Edit permissions
                  </button>
                  <button
                    type="button"
                    className="text-button"
                    disabled={loadingDetail || editing || deleting}
                    aria-disabled={toggling || undefined}
                    onClick={() => void handleToggleEnabled()}
                  >
                    <Icon name={detail.enabled ? "off" : "power"} size={16} />
                    {detail.enabled ? "Disable" : "Enable"}
                  </button>
                </div>
              ) : null}
            </div>
            {detailError === gone ? (
              <p className="form-warning" role="alert">
                {detailError}
              </p>
            ) : detailError ? (
              <LoadProblem text={detailError} onRetry={() => openDetails(selected)} />
            ) : null}
            {detail && actionError ? (
              <p className="form-warning" role="alert">
                {actionError}
              </p>
            ) : null}
            {detail && ended ? (
              <p className={ended === notEndedCopy ? "form-warning" : "muted-copy"} role="status">
                {ended}
              </p>
            ) : null}
            {createdTicket ? null : ticketCard}
            {detail && !ticket && notSaved === selected ? <NotSavedWarning /> : null}
            {connectionError && !detailError ? <LoadProblem text={connectionError} onRetry={loadConnectionAgain} /> : null}
            {loadingConnection && !connection && shown && !shown.protected && !detailError ? (
              <ConnectSkeleton username={selected} enabled={shown.enabled} containers={hadContainers.current} />
            ) : null}
            {connection && detail && connection.maskedUrl !== "" ? (
              <HowToConnect
                connection={connection}
                enabled={detail.enabled}
                disabled={loadingDetail || busyElsewhere}
                busy={copying || revealing}
                copied={copied}
                onCopy={(which, button) => {
                  ticketOpener.current = button;
                  void handleCopyUrl(which);
                }}
                onRetry={loadConnectionAgain}
                onRotate={list.kind === "ok" && ticket === null && !loadingDetail && !busyElsewhere ? askToRotate : undefined}
                onElsewhere={showTunnel}
                onContainers={() => onSelectArticle("redis-connect", headingPlace("From a container on this server"))}
              />
            ) : null}
            {revealError && !ticket ? (
              <p className="form-warning" role="alert">
                {revealError}
              </p>
            ) : null}
            {shown ? (
              <Access user={shown} queueKind={detail?.queue_kind ?? ""} messages={(detail?.channels.length ?? 0) > 0} onShowKeys={onShowKeys}>
                {shown.protected ? null : <StoredKeys view={keys.view} onRetry={keys.again} />}
              </Access>
            ) : null}
            {detail && !detail.protected ? (
              <RefusedLately
                // What new permissions allow is no longer in the answer.
                key={`${detail.username} ${detail.preset} ${detail.key_pattern} ${detail.commands.length}`}
                username={detail.username}
                onAllow={
                  list.kind === "ok" && ticket === null && !loadingDetail && !busyElsewhere ? (command, button) => askToEdit(button, command) : undefined
                }
                onPrefixHelp={() => onSelectArticle("redis-connect", headingPlace("Set the prefix"))}
              />
            ) : null}
            {loadingDetail && !detail ? <RulesSkeleton /> : null}
            {detail ? <Rules user={detail} /> : null}
            {detail && list.kind === "ok" && !detail.protected ? (
              <div className="danger-zone">
                {keys.found ? (
                  <DeleteKeysRow
                    key={detail.username}
                    csrf={csrf}
                    username={detail.username}
                    found={keys.found}
                    disabled={loadingDetail || busyElsewhere || ticket !== null || keys.view.kind === "loading"}
                    onDeleted={keys.again}
                  />
                ) : null}
                <div className="danger-zone-row">
                  <div>
                    <h3>Delete this user</h3>
                    <p>Its password stops working and its connections end at once. Its keys stay in Redis.</p>
                  </div>
                  <button
                    ref={deleteRef}
                    type="button"
                    className="danger-button"
                    disabled={loadingDetail || deleting || toggling || rotating || editing || ticket !== null}
                    onClick={() => {
                      setDeleteError("");
                      setDeleteConfirmation("");
                      setDeletePassword("");
                      setDeleteOpen(true);
                    }}
                  >
                    Delete
                  </button>
                </div>
              </div>
            ) : null}
            {detail?.protected ? (
              <p className="muted-copy acl-protected-note">Redis or Redgres depends on this account, so it cannot be changed here.</p>
            ) : null}
          </section>
        </>
      ) : null}
      {/* Taking thousands of rows away and drawing them again makes a slow computer stand still for seconds each time. */}
      {selected === null || (list.kind === "ok" && list.users.length > longList) ? (
        <div ref={browserRef} className="browse" tabIndex={-1} hidden={selected !== null}>
          {ticket ? null : notSavedAlert}
          {listAlert ? (
            <p className="form-warning" role="alert">
              {listAlert}
            </p>
          ) : null}
          {list.kind === "error" ? (
            <LoadProblem
              text={list.copy}
              onRetry={() => {
                setList({ kind: "loading" });
                void requestList(searchText.trim());
              }}
            />
          ) : null}
          {list.kind === "loading" ? <LedgerSkeleton /> : null}
          {empty ? (
            <div className="empty-state">
              <EngineMark service="redis" size={32} />
              <h2>{emptyUsers}</h2>
              <p className="muted-copy">Create one for each application. Each gets its own password and reaches only its own keys.</p>
            </div>
          ) : null}
          {searchable ? (
            <form
              className="sheet-search browse-search"
              role="search"
              onSubmit={(event) => {
                event.preventDefault();
                search(searchText.trim());
              }}
            >
              <Icon name="search" size={16} />
              <input
                type="search"
                aria-label="Search ACL users"
                placeholder="Search by name"
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                autoCorrect="off"
                maxLength={128}
                value={searchText}
                onChange={(event) => {
                  setSearchText(event.target.value);
                  if (event.target.value === "") {
                    search("");
                  }
                }}
              />
              <button type="submit" className="text-button">
                Search
              </button>
            </form>
          ) : null}
          {list.kind === "ok" && list.users.length === 0 && list.q !== "" ? (
            <p className="muted-copy" role="status">
              No ACL user has “{list.q}” in the name.
            </p>
          ) : null}
          {list.kind === "ok" && list.users.length > 0 ? (
            <>
              <div className="browse-head" aria-hidden="true">
                <span>Name</span>
                <span>May do</span>
                <span>Keys</span>
              </div>
              <ul className={list.users.length > longList ? "browse-list browse-list-long" : "browse-list"} aria-label="ACL users">
                {list.users.map((item) => (
                  <UserRow key={item.username} item={item} onOpen={openFromRow} />
                ))}
              </ul>
              {searchable ? (
                <div className="browse-more">
                  <p role="status">
                    {list.users.length < list.total ? `${formatCount(list.users.length)} of ${countOf(list.total, "user")} shown` : countOf(list.total, "user")}
                  </p>
                  {list.next !== "" ? (
                    <button type="button" className="text-button" aria-disabled={loadingMore || undefined} onClick={() => void requestMore()}>
                      Load more
                    </button>
                  ) : null}
                </div>
              ) : null}
              {moreError ? <LoadProblem text={moreError} onRetry={() => void requestMore()} /> : null}
            </>
          ) : null}
        </div>
      ) : null}
    </article>
  );
}

const UserRow = memo(function UserRow({ item, onOpen }: { item: ListUser; onOpen: (username: string) => void }) {
  return (
    <li>
      <button type="button" className="browse-row" data-row={item.username} onClick={() => onOpen(item.username)}>
        <span className="browse-row-name">
          <IsolatedId value={item.username} />
        </span>{" "}
        <span className="browse-row-about">
          <span>{presetLabel(item.preset)}</span> <span className="acl-row-on">on</span>{" "}
          <span>{item.key_pattern === "" ? "no keys" : <IsolatedId value={item.key_pattern} />}</span>
        </span>{" "}
        <span className="browse-row-states">
          {item.enabled ? null : <span className="not-connected">Disabled</span>}
          {item.protected ? <ProtectedMark /> : null}
          {item.limited ? <span className="acl-state">Limited</span> : null}
        </span>
      </button>
    </li>
  );
});

function NotSavedWarning() {
  return (
    <p className="form-warning" role="alert">
      {notSavedCopy}
    </p>
  );
}

function ProtectedMark() {
  return (
    <span className="acl-state">
      <Icon name="lock" size={14} />
      <span>Protected</span>
    </span>
  );
}

function LedgerSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading ACL users.
      </p>
      <div className="browse-list browse-list-loading" aria-hidden="true">
        {["a", "b", "c", "d", "e"].map((key) => (
          <div key={key}>
            <div className="browse-row">
              <span className="loading-line" />
              <span className="loading-line" />
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

function RulesSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading details.
      </p>
      <div className="acl-rules-loading" aria-hidden="true">
        <span className="loading-line" />
        <span className="loading-line" />
        <span className="loading-line" />
        <span className="loading-line" />
      </div>
    </>
  );
}

function accessNote(user: ListUser, queueKind: string): string {
  if (user.limited) {
    return "Its rules match no preset.";
  }
  return user.preset === "custom" ? "Runs only the commands listed below." : presetPurpose(user.preset, queueKind);
}

/** The group of keys a pattern names, such as `shop:` for `shop:*`. Null for any other pattern. */
function keyGroup(pattern: string): string | null {
  const group = pattern.endsWith("*") ? pattern.slice(0, -1) : null;
  return group !== null && /^$|^[^*?[\]\\]+:$/.test(group) ? group : null;
}

function Access({
  user,
  queueKind,
  messages,
  onShowKeys,
  children,
}: {
  user: ListUser;
  queueKind: string;
  /** It may use channels, which are held to the same prefix. */
  messages: boolean;
  onShowKeys?: (prefix: string) => void;
  /** More facts. */
  children?: ReactNode;
}) {
  const group = keyGroup(user.key_pattern);
  const queue = QUEUE_KINDS.find((option) => option.value === queueKind);
  return (
    <dl className="fact-list acl-access">
      <div>
        <dt>Permission preset</dt>
        <dd>
          <span className="acl-fact">
            {presetLabel(user.preset)}
            {queue ? `, ${queue.label.toLowerCase()}` : ""}
          </span>
          <span className="acl-fact-note">{accessNote(user, queueKind)}</span>
        </dd>
      </div>
      <div>
        <dt>Key prefix</dt>
        <dd>
          <span className="acl-fact">
            <IsolatedId value={user.key_pattern === "" ? "—" : user.key_pattern} />
          </span>
          <span className="acl-fact-note">
            <KeyReach pattern={user.key_pattern} messages={messages} />
          </span>
          {onShowKeys && group !== null ? (
            <button type="button" className="link-button acl-show-keys" onClick={() => onShowKeys(group)}>
              Show these keys
            </button>
          ) : null}
        </dd>
      </div>
      {children}
    </dl>
  );
}

function Rules({ user }: { user: DetailUser }) {
  const listed = user.commands.length > 0;
  const limited = user.limited ? <p className="acl-limited">{limitedCopy}</p> : null;
  return (
    <>
      {user.byHand.length > 0 ? null : limited}
      {user.byHand.length > 0 ? (
        <div className="acl-rules">
          <div className="acl-rules-head">
            <h3>Rules added by hand</h3>
            <span className="muted-copy">Outside Redgres. New permissions take them away, after a question</span>
          </div>
          <CommandList values={user.byHand} />
          {limited}
        </div>
      ) : null}
      {listed || !user.limited ? (
        <div className="acl-rules">
          <div className="acl-rules-head">
            <h3>Commands</h3>
            {listed ? <span className="muted-copy metric">{user.commands.length}</span> : null}
          </div>
          <Commands values={user.commands} />
        </div>
      ) : null}
      {user.categories.length > 0 ? (
        <div className="acl-rules">
          <div className="acl-rules-head">
            <h3>Categories</h3>
            <span className="muted-copy">Named in its rules, allowed or denied</span>
          </div>
          <CommandList values={user.categories} />
        </div>
      ) : null}
    </>
  );
}
