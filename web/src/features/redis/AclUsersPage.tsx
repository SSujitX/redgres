import { useEffect, useRef, useState } from "react";
import { urlReach } from "../../api/postgresAccess";
import {
  createRedisUser,
  deleteRedisUser,
  disableRedisUser,
  enableRedisUser,
  errorMessage,
  fetchRedisUser,
  fetchRedisUsers,
  patchRedisUser,
  rotateRedisUser,
  type RedisAclPreset,
  type RedisAclQueueKind,
  type RedisAclUserListItem,
} from "../../api/redis";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import Icon, { EngineMark } from "../../components/icons";
import NameText from "../../components/NameText";
import { confirmLeave } from "../../components/leaveGuard";
import ItemStrip from "../../components/ItemStrip";
import { useInspectorFocus } from "../../components/useInspectorFocus";
import { headingPlace } from "../docs/places";
import CreateAclUserForm from "./CreateAclUserForm";
import CredentialTicket, { type ShownCredential } from "./CredentialTicket";
import DeleteAclUserDialog from "./DeleteAclUserDialog";
import EditPermissionsDialog from "./EditPermissionsDialog";
import { CommandList, KeyReach, presetLabel, presetPurpose, QUEUE_KINDS } from "./permissions";
import RotatePasswordDialog from "./RotatePasswordDialog";

const sessionExpired = "Your session has expired. Sign in again to continue.";
const notConfigured = "Redis is not set up.";
const emptyUsers = "No ACL users yet.";
const truncatedCopy = "ACL user list truncated.";
const notFound = "ACL user not found.";
const redisUnavailable = "Redis is unavailable.";
const protectedCopy = "This Redis user is protected.";
const notSavedCopy = "Redis has no ACL file, so this change is lost when Redis restarts.";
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
};

type ListView =
  | { kind: "loading" }
  | { kind: "session_expired" }
  | { kind: "not_configured" }
  | { kind: "unavailable"; copy: string }
  | { kind: "error"; copy: string }
  | { kind: "ok"; users: ListUser[]; truncated: boolean };

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function unavailableCopy(reason: string | undefined): string {
  switch (reason) {
    case "auth_failed":
      return "Redis authentication failed.";
    case "permission_denied":
      return "Redis permission denied.";
    case "unreachable":
      return "Redis is unreachable.";
    default:
      return redisUnavailable;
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
  if (value === "read-only" || value === "queue-worker" || value === "cache-read-write" || value === "custom") {
    return value;
  }
  return "custom";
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
  const urls = asRecord(record.urls);
  const url = urls ? stringField(urls, "primary") : "";
  if (url === "") {
    return { username, password };
  }
  return { username, password, url, reach: urlReach(urls?.reach) };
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

export default function AclUsersPage({
  csrf,
  focusUsername = null,
  focusNonce = 0,
  onOpened,
  onShowKeys,
  onSelectArticle = () => {},
}: AclUsersPageProps) {
  const [list, setList] = useState<ListView>({ kind: "loading" });
  const [selected, setSelected] = useState<string | null>(null);
  const [detail, setDetail] = useState<DetailUser | null>(null);
  const [detailError, setDetailError] = useState("");
  const [loadingDetail, setLoadingDetail] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");
  const [ticket, setTicket] = useState<ShownCredential | null>(null);
  const [pendingInspect, setPendingInspect] = useState<string | null>(null);
  const [toggling, setToggling] = useState(false);
  const [actionError, setActionError] = useState("");
  /** The user whose last change Redis will forget, so the warning stays with that change. */
  const [notSaved, setNotSaved] = useState<string | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [rotateOpen, setRotateOpen] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [rotateError, setRotateError] = useState("");
  const [editOpen, setEditOpen] = useState(false);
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
  const rotateAbort = useRef<AbortController | null>(null);
  const editAbort = useRef<AbortController | null>(null);
  const deleteAbort = useRef<AbortController | null>(null);
  const inspectorRef = useRef<HTMLElement | null>(null);
  const browserRef = useRef<HTMLDivElement | null>(null);
  const createRef = useRef<HTMLButtonElement | null>(null);
  const rotateRef = useRef<HTMLButtonElement | null>(null);
  const editRef = useRef<HTMLButtonElement | null>(null);
  const deleteRef = useRef<HTMLButtonElement | null>(null);
  const returnToRow = useInspectorFocus(selected, browserRef, inspectorRef);

  // A result that removes the focused control must not leave focus on <body>.
  useEffect(() => {
    if (detailError && document.activeElement === document.body) {
      inspectorRef.current?.focus();
    }
  }, [detailError]);

  function applyListResult(
    result: Awaited<ReturnType<typeof fetchRedisUsers>>,
    controller: AbortController,
  ) {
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
    if (result.status === 200 && result.body.state === "not_configured") {
      setList({ kind: "not_configured" });
      return;
    }
    if (result.status === 200 && result.body.state === "unavailable") {
      setList({ kind: "unavailable", copy: unavailableCopy(result.body.reason) });
      return;
    }
    if (result.status === 200 && result.body.state === "ok" && Array.isArray(result.body.users)) {
      const users = result.body.users.flatMap((item: RedisAclUserListItem) => {
        const parsed = parseListUser(item);
        return parsed ? [parsed] : [];
      });
      setList({ kind: "ok", users, truncated: result.body.truncated === true });
      return;
    }
    setList({ kind: "error", copy: errorMessage(result.body, redisUnavailable) });
  }

  async function requestList() {
    listAbort.current?.abort();
    const controller = new AbortController();
    listAbort.current = controller;
    try {
      applyListResult(await fetchRedisUsers({ signal: controller.signal }), controller);
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setList({ kind: "error", copy: redisUnavailable });
    }
  }

  async function retryList() {
    if (retrying) {
      return;
    }
    // The button disappears when the list arrives.
    browserRef.current?.focus();
    setRetrying(true);
    await requestList();
    setRetrying(false);
  }

  useEffect(() => {
    void requestList();
    return () => {
      listAbort.current?.abort();
      selectionAbort.current?.abort();
      toggleAbort.current?.abort();
      rotateAbort.current?.abort();
      editAbort.current?.abort();
      deleteAbort.current?.abort();
    };
  }, []);

  function clearTicket() {
    setTicket(null);
    setPendingInspect(null);
  }

  function openDetails(username: string) {
    clearTicket();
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
    void loadDetail(username, controller);
  }

  useEffect(() => {
    if (!focusUsername) {
      return;
    }
    openDetails(focusUsername);
  }, [focusUsername, focusNonce]);

  function backToUsers() {
    returnToRow(selected);
    clearTicket();
    clearSelection();
  }

  function clearSelection() {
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
        setDetailError(errorMessage(result.body, notFound));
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
        setDetailError(unavailableCopy(result.body.reason));
        return;
      }
      setDetail(null);
      setDetailError(errorMessage(result.body, redisUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDetail(null);
      setDetailError(redisUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setLoadingDetail(false);
      }
    }
  }

  function dismissTicket() {
    const name = pendingInspect;
    setTicket(null);
    setPendingInspect(null);
    if (name) {
      openDetails(name);
      return;
    }
    if (selected) {
      const username = selected;
      void requestList();
      selectionAbort.current?.abort();
      const controller = new AbortController();
      selectionAbort.current = controller;
      setLoadingDetail(true);
      setActionError("");
      inspectorRef.current?.focus();
      void loadDetail(username, controller);
    }
  }

  async function handleCreate(
    username: string,
    keyPattern: string,
    preset: RedisAclPreset,
    queueKind?: RedisAclQueueKind,
    commands?: string[],
  ) {
    setCreating(true);
    setCreateError("");
    try {
      const result = await createRedisUser(
        username,
        keyPattern,
        csrf,
        preset === "custom" ? { preset, commands: commands ?? [] } : { preset, queueKind },
      );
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
          setCreateError(errorMessage(result.body, redisUnavailable));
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
      setCreateError(errorMessage(result.body, redisUnavailable));
    } catch {
      setCreateError(redisUnavailable);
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
        setDetailError(errorMessage(result.body, notFound));
        return;
      }
      if (result.status === 200) {
        const parsed = parseDetailUser(result.body.user);
        if (parsed && parsed.username === username) {
          setDetail(parsed);
          setNotSaved(result.body.acl_persisted === false ? username : null);
          setList((current) => {
            if (current.kind !== "ok") {
              return current;
            }
            return {
              ...current,
              users: current.users.map((item) =>
                item.username === parsed.username ? { ...item, enabled: parsed.enabled } : item,
              ),
            };
          });
          return;
        }
      }
      setActionError(errorMessage(result.body, redisUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setActionError(redisUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setToggling(false);
      }
    }
  }

  async function handleRotate() {
    if (!detail || detail.protected || list.kind !== "ok" || rotating || ticket || deleting) {
      return;
    }
    const username = detail.username;
    setRotating(true);
    setRotateError("");
    setActionError("");
    rotateAbort.current?.abort();
    const controller = new AbortController();
    rotateAbort.current = controller;
    try {
      const result = await rotateRedisUser(username, csrf, { signal: controller.signal });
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
        setDetailError(errorMessage(result.body, notFound));
        return;
      }
      if (result.status === 403) {
        setRotateError(errorMessage(result.body, protectedCopy));
        return;
      }
      if (result.status === 200) {
        const shown = parseCredential(result.body.credential);
        if (!shown) {
          setRotateError(errorMessage(result.body, redisUnavailable));
          return;
        }
        setRotateOpen(false);
        setRotateError("");
        setTicket(shown);
        setNotSaved(result.body.acl_persisted === false ? username : null);
        return;
      }
      setRotateError(errorMessage(result.body, redisUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setRotateError(redisUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setRotating(false);
      }
    }
  }

  async function handlePatch(
    keyPattern: string,
    preset: RedisAclPreset,
    queueKind?: RedisAclQueueKind,
    commands?: string[],
  ) {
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
      const result = await patchRedisUser(
        username,
        csrf,
        preset === "custom"
          ? { keyPattern, preset, commands: commands ?? [] }
          : { keyPattern, preset, queueKind },
        { signal: controller.signal },
      );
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
        setDetailError(errorMessage(result.body, notFound));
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
      setEditError(errorMessage(result.body, redisUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setEditError(redisUnavailable);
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
        setDetailError(errorMessage(result.body, notFound));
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
      setDeleteError(errorMessage(result.body, redisUnavailable));
    } catch (err) {
      if (controller.signal.aborted || isAbortError(err)) {
        return;
      }
      setDeleteError(redisUnavailable);
    } finally {
      if (!controller.signal.aborted) {
        setDeleting(false);
      }
    }
  }

  const listAlert =
    list.kind === "session_expired"
      ? sessionExpired
      : list.kind === "not_configured"
        ? notConfigured
        : list.kind === "unavailable"
          ? list.copy
          : list.kind === "error"
            ? list.copy
            : "";

  const empty = list.kind === "ok" && list.users.length === 0;
  const createdTicket = ticket !== null && pendingInspect !== null;
  // The list already knows most of a user, so opening one does not start blank.
  const shown: ListUser | null =
    detail ??
    (loadingDetail && list.kind === "ok" ? (list.users.find((item) => item.username === selected) ?? null) : null);

  const notSavedAlert = notSaved !== null ? <NotSavedWarning /> : null;
  const ticketCard = ticket ? (
    <div className="browse-ticket">
      {notSavedAlert}
      <CredentialTicket
        credential={ticket}
        onDismiss={dismissTicket}
        onLeave={clearTicket}
        onElsewhere={() => onSelectArticle("redis-connect", headingPlace("From another machine"))}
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
            names={list.kind === "ok" ? list.users.map((item) => item.username) : []}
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
          onSubmit={(username, keyPattern, preset, queueKind, commands) =>
            void handleCreate(username, keyPattern, preset, queueKind, commands)
          }
        />
      ) : null}
      {rotateOpen && detail ? (
        <RotatePasswordDialog
          username={detail.username}
          error={rotateError}
          submitting={rotating}
          returnFocusRef={rotateRef}
          onCancel={() => {
            if (rotating) {
              return;
            }
            setRotateOpen(false);
            setRotateError("");
          }}
          onConfirm={() => void handleRotate()}
        />
      ) : null}
      {editOpen && detail ? (
        <EditPermissionsDialog
          username={detail.username}
          keyPattern={detail.key_pattern}
          preset={namedPreset(detail.preset)}
          queueKind={namedQueueKind(detail.queue_kind)}
          inspectCommands={detail.commands}
          error={editError}
          submitting={editing}
          returnFocusRef={editRef}
          onCancel={() => {
            if (editing) {
              return;
            }
            setEditOpen(false);
            setEditError("");
          }}
          onSubmit={(keyPattern, preset, queueKind, commands) =>
            void handlePatch(keyPattern, preset, queueKind, commands)
          }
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
          {createdTicket ? null : ticketCard}
          <section
            ref={inspectorRef}
            className="open-item"
            aria-label="ACL user details"
            aria-busy={loadingDetail}
            tabIndex={-1}
          >
            <div className="open-head">
              <div className="open-title">
                <h2>
                  <IsolatedId value={selected} />
                </h2>
                {shown ? (
                  <p className="acl-about">
                    {shown.enabled ? (
                      <span className="status-ok">Enabled</span>
                    ) : (
                      <span className="not-connected">Disabled</span>
                    )}
                    {shown.protected ? <ProtectedMark /> : null}
                  </p>
                ) : null}
              </div>
              {detail && list.kind === "ok" && !detail.protected ? (
                <div className="form-actions">
                  <button
                    ref={editRef}
                    type="button"
                    className="text-button"
                    disabled={loadingDetail || editing || toggling || rotating || deleting || ticket !== null}
                    onClick={() => {
                      setEditError("");
                      setEditOpen(true);
                    }}
                  >
                    <Icon name="sliders" size={16} />
                    Edit permissions
                  </button>
                  <button
                    ref={rotateRef}
                    type="button"
                    className="text-button"
                    disabled={loadingDetail || rotating || ticket !== null || editing || deleting}
                    onClick={() => {
                      setRotateError("");
                      setRotateOpen(true);
                    }}
                  >
                    <Icon name="refresh" size={16} />
                    Rotate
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
            {detailError ? (
              <p className="form-warning" role="alert">
                {detailError}
              </p>
            ) : null}
            {detail && actionError ? (
              <p className="form-warning" role="alert">
                {actionError}
              </p>
            ) : null}
            {detail && !ticket && notSaved === selected ? <NotSavedWarning /> : null}
            {shown ? <Access user={shown} queueKind={detail?.queue_kind ?? ""} onShowKeys={onShowKeys} /> : null}
            {loadingDetail && !detail ? <RulesSkeleton /> : null}
            {detail ? <Rules user={detail} /> : null}
            {detail && list.kind === "ok" && !detail.protected ? (
              <div className="danger-zone">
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
              <p className="muted-copy acl-protected-note">
                Redis or Redgres depends on this account, so it cannot be changed here.
              </p>
            ) : null}
          </section>
        </>
      ) : (
        <div ref={browserRef} className="browse" tabIndex={-1}>
          {ticket ? null : notSavedAlert}
          {listAlert ? (
            <p className="form-warning" role="alert">
              {listAlert}
            </p>
          ) : null}
          {list.kind === "unavailable" || list.kind === "error" ? (
            <button
              type="button"
              className="text-button acl-retry"
              aria-disabled={retrying || undefined}
              onClick={() => void retryList()}
            >
              Try again
            </button>
          ) : null}
          {list.kind === "loading" ? <LedgerSkeleton /> : null}
          {empty ? (
            <div className="empty-state">
              <EngineMark service="redis" size={32} />
              <h2>{emptyUsers}</h2>
              <p className="muted-copy">
                Create one for each application. Each gets its own password and reaches only its own keys.
              </p>
            </div>
          ) : null}
          {list.kind === "ok" && list.truncated ? (
            <p className="form-warning" role="alert">
              {truncatedCopy}
            </p>
          ) : null}
          {list.kind === "ok" && !empty ? (
            <>
              <div className="browse-head" aria-hidden="true">
                <span>Name</span>
                <span>May do</span>
                <span>Keys</span>
              </div>
              <ul className="browse-list" aria-label="ACL users">
                {list.users.map((item) => (
                  <li key={item.username}>
                    <button
                      type="button"
                      className="browse-row"
                      data-row={item.username}
                      onClick={() => confirmLeave(() => openDetails(item.username))}
                    >
                      <span className="browse-row-name">
                        <IsolatedId value={item.username} />
                      </span>{" "}
                      <span className="browse-row-about">
                        <span>{presetLabel(item.preset)}</span> <span className="acl-row-on">on</span>{" "}
                        <span>
                          {item.key_pattern === "" ? "no keys" : <IsolatedId value={item.key_pattern} />}
                        </span>
                      </span>{" "}
                      <span className="browse-row-states">
                        {item.enabled ? null : <span className="not-connected">Disabled</span>}
                        {item.protected ? <ProtectedMark /> : null}
                        {item.limited ? <span className="acl-state">Limited</span> : null}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </>
          ) : null}
        </div>
      )}
    </article>
  );
}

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
  onShowKeys,
}: {
  user: ListUser;
  queueKind: string;
  onShowKeys?: (prefix: string) => void;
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
            <KeyReach pattern={user.key_pattern} />
          </span>
          {onShowKeys && group !== null ? (
            <button type="button" className="link-button acl-show-keys" onClick={() => onShowKeys(group)}>
              Show these keys
            </button>
          ) : null}
        </dd>
      </div>
    </dl>
  );
}

function Rules({ user }: { user: DetailUser }) {
  const listed = user.commands.length > 0;
  return (
    <>
      {user.limited ? (
        <p className="acl-limited">
          {limitedCopy}
          {user.protected ? "" : " Saving new permissions replaces all of its rules."}
        </p>
      ) : null}
      {listed || !user.limited ? (
        <div className="acl-rules">
          <div className="acl-rules-head">
            <h3>Commands</h3>
            {listed ? <span className="muted-copy metric">{user.commands.length}</span> : null}
          </div>
          {listed ? <CommandList values={user.commands} /> : <p className="muted-copy">No commands.</p>}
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
