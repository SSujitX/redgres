import { useEffect, useRef, useState } from "react";
import { deleteApiKey, errorMessage, fetchApiKeys, type ApiKey, type ApiKeyList } from "../../api/apiKeys";
import { WhenStamp } from "../../components/AuditText";
import BreakAfter from "../../components/BreakAfter";
import CopyCommand from "../../components/CopyCommand";
import Dialog from "../../components/Dialog";
import Icon from "../../components/icons";
import NameText from "../../components/NameText";
import type { SectionId } from "../../nav";
import { formatDay } from "../../text/auditText";
import { displayText } from "../../text/displayText";
import { countOf } from "../../text/formatCount";
import ApiFrame from "./ApiFrame";
import Connect from "./Connect";
import { sshCommand } from "./clientSettings";
import KeyTicket from "./KeyTicket";
import NewKeyDialog from "./NewKeyDialog";
import { rightsText } from "./rights";

const notLoaded = "The keys could not be loaded. Try again.";
const notDeleted = "The key could not be deleted. Try again.";
const shownFirst = 10;
const day = 24 * 60 * 60 * 1000;
const soon = 14;

type KeysViewProps = {
  csrf: string;
  onNavigate: (id: SectionId) => void;
  onSelectArticle: (id: string, place?: string) => void;
};

export default function KeysView({ csrf, onNavigate, onSelectArticle }: KeysViewProps) {
  const [list, setList] = useState<ApiKeyList | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [version, setVersion] = useState(0);
  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<ApiKey | null>(null);
  /** The only place that holds a whole key. It goes with the ticket, or with the page. */
  const [made, setMade] = useState<{ key: ApiKey; secret: string } | null>(null);
  const [copied, setCopied] = useState(false);
  const newKeyRef = useRef<HTMLButtonElement>(null);
  const keysRef = useRef<HTMLElement>(null);
  const deleteRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    fetchApiKeys(controller.signal).then(
      ({ status, body }) => {
        if (controller.signal.aborted) {
          return;
        }
        if (status === 200 && body.keys && body.endpoint) {
          setList({ keys: body.keys, endpoint: body.endpoint, limit: body.limit ?? 0, secure: body.secure === true });
          setError("");
        } else {
          setError(errorMessage(body, notLoaded));
        }
        setLoading(false);
      },
      () => {
        if (!controller.signal.aborted) {
          setError(notLoaded);
          setLoading(false);
        }
      },
    );
    return () => controller.abort();
  }, [version]);

  const refresh = () => setVersion((current) => current + 1);
  const working = list?.keys.filter((key) => !key.expired) ?? [];
  const full = list !== null && working.length >= list.limit;

  function closeTicket() {
    setMade(null);
    keysRef.current?.focus();
  }

  const newKey = (
    <button
      ref={newKeyRef}
      type="button"
      className="primary-button"
      disabled={full || made !== null}
      onClick={() => setCreating(true)}
    >
      New key
    </button>
  );
  const empty = list?.keys.length === 0;

  return (
    <ApiFrame view="api-keys" onNavigate={onNavigate} action={list?.secure && !empty ? newKey : null}>
      {list && !list.secure ? <NotSecure list={list} onNavigate={onNavigate} /> : null}
      <section ref={keysRef} className="api-section" aria-labelledby="keys-heading" aria-busy={loading} tabIndex={-1}>
        <div className="api-section-head">
          <h2 id="keys-heading">Keys</h2>
          {list && !empty ? (
            <button type="button" className="text-button quiet-button" onClick={refresh}>
              <Icon name="refresh" size={16} />
              Refresh
            </button>
          ) : null}
        </div>
        {error ? (
          <div className="api-problem">
            <p className="form-warning" role="alert">
              {error}
            </p>
            {list ? null : (
              <button type="button" className="text-button" onClick={refresh}>
                Try again
              </button>
            )}
          </div>
        ) : null}
        {list === null && !error ? <KeysSkeleton /> : null}
        {full ? (
          <p className="muted-copy keys-full">
            {list.limit} keys work now, and that is the most there can be. Delete one to make another.
          </p>
        ) : null}
        {empty ? (
          <div className="empty-state api-empty">
            <Icon name="plugs" size={32} />
            <h3>No keys yet</h3>
            <p className="muted-copy">
              A key lets one script or one AI assistant work with this server without your password. You choose what it may
              do and when it ends.
            </p>
            {list.secure ? newKey : null}
          </div>
        ) : null}
        {list && !empty ? (
          <KeyList
            keys={list.keys}
            onDelete={(key, button) => {
              deleteRef.current = button;
              setDeleting(key);
            }}
          />
        ) : null}
      </section>
      {made ? (
        <KeyTicket
          key={made.key.id}
          name={made.key.name}
          secret={made.secret}
          copied={copied}
          onCopied={() => setCopied(true)}
          onDismiss={closeTicket}
        />
      ) : null}
      {list ? (
        <Connect
          endpoint={list.endpoint}
          made={made ? { prefix: made.key.prefix, secret: made.secret } : null}
          onCopied={() => setCopied(true)}
          onNavigate={onNavigate}
          onSelectArticle={onSelectArticle}
        />
      ) : null}
      {creating ? (
        <NewKeyDialog
          csrf={csrf}
          taken={working.map((key) => key.name)}
          returnFocusRef={newKeyRef}
          onCancel={() => setCreating(false)}
          onMade={(key, secret) => {
            setCreating(false);
            setCopied(false);
            setMade({ key, secret });
            refresh();
          }}
        />
      ) : null}
      {deleting ? (
        <DeleteKeyDialog
          csrf={csrf}
          apiKey={deleting}
          returnFocusRef={deleteRef}
          onCancel={() => setDeleting(null)}
          onDeleted={() => {
            setDeleting(null);
            setList((current) => current && { ...current, keys: current.keys.filter((key) => key.id !== deleting.id) });
            if (made?.key.id === deleting.id) {
              setMade(null);
            }
            keysRef.current?.focus();
            refresh();
          }}
        />
      ) : null}
    </ApiFrame>
  );
}

function NotSecure({ list, onNavigate }: { list: ApiKeyList; onNavigate: (id: SectionId) => void }) {
  return (
    <section className="api-section api-not-secure" aria-labelledby="not-secure-heading">
      <h2 id="not-secure-heading">No key can be made on this address</h2>
      <p>
        This page was opened without encryption, so somebody on the way could read the new key. Open the console through SSH
        first. Keys that exist can still be deleted here.
      </p>
      <p>On your own computer, run this and leave it open:</p>
      <CopyCommand label="Copy the SSH command" text={sshCommand(list.endpoint, window.location.hostname)} />
      <p>
        Then open <code>{list.endpoint.loopback}</code> in your browser.
      </p>
      <p>
        With a domain you need no SSH for this. Connect one in{" "}
        <button type="button" className="doc-link" onClick={() => onNavigate("domain")}>
          Domain &amp; Network
        </button>
        .
      </p>
    </section>
  );
}

function KeysSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading the keys.
      </p>
      <div className="key-list" aria-hidden="true">
        {Array.from({ length: 3 }, (_, index) => (
          <div key={index} className="key-row">
            <span className="loading-line" />
            <span className="loading-line" />
          </div>
        ))}
      </div>
    </>
  );
}

function KeyList({ keys, onDelete }: { keys: ApiKey[]; onDelete: (key: ApiKey, button: HTMLButtonElement) => void }) {
  const [all, setAll] = useState(false);
  const listRef = useRef<HTMLUListElement>(null);
  const shown = all ? keys : keys.slice(0, shownFirst);
  return (
    <>
      <div className="key-row key-list-head" aria-hidden="true">
        <span>Name</span>
        <span>What it may do</span>
        <span>Last use</span>
        <span>Ends</span>
      </div>
      <ul ref={listRef} className="key-list">
        {shown.map((key) => (
          <li key={key.id} className="key-row">
            <div className="key-name">
              <h3>
                <NameText value={key.name} />
              </h3>
              <span className="identifier">{displayText(key.prefix)}…</span>
            </div>
            <p className="key-may">{rightsText(key.capabilities)}</p>
            <LastUse apiKey={key} />
            <Ends apiKey={key} />
            <button
              type="button"
              className="text-button quiet-button"
              aria-label={`Delete ${displayText(key.name)}`}
              onClick={(event) => onDelete(key, event.currentTarget)}
            >
              Delete
            </button>
          </li>
        ))}
      </ul>
      {shown.length < keys.length ? (
        <button
          type="button"
          className="text-button key-more"
          onClick={() => {
            setAll(true);
            // The button goes away, so the focus goes on where the list does.
            requestAnimationFrame(() =>
              listRef.current?.children[shownFirst]?.querySelector<HTMLElement>("button")?.focus({ preventScroll: true }),
            );
          }}
        >
          Show {keys.length - shown.length} more
        </button>
      ) : null}
    </>
  );
}

function LastUse({ apiKey }: { apiKey: ApiKey }) {
  if (!apiKey.last_used_at) {
    return (
      <p className="key-used">
        <span className="key-label">Last use: </span>Never used
      </p>
    );
  }
  const from = apiKey.last_used_from ?? "";
  return (
    <p className="key-used">
      <span className="key-label">Last use: </span>
      <WhenStamp value={apiKey.last_used_at} brief />
      <span className="key-note">
        {/^(127\.|::1$)/.test(from) ? (
          "through SSH or on the server"
        ) : from ? (
          <>
            from <BreakAfter mark=":" text={displayText(from)} />
          </>
        ) : (
          "from an unknown address"
        )}
      </span>
    </p>
  );
}

function Ends({ apiKey }: { apiKey: ApiKey }) {
  const left = Math.ceil((Date.parse(apiKey.expires_at) - Date.now()) / day);
  const rest = left <= 1 ? "within a day" : `in ${countOf(left, "day")}`;
  return (
    <p className="key-ends">
      <span className="key-label">{apiKey.expired ? "Ended: " : "Ends: "}</span>
      <time dateTime={apiKey.expires_at}>{formatDay(apiKey.expires_at)}</time>
      {apiKey.expired ? (
        <span className="key-note key-expired">Expired</span>
      ) : left <= soon ? (
        <span className="key-note key-soon">Ends soon, {rest}</span>
      ) : (
        <span className="key-note">{rest}</span>
      )}
    </p>
  );
}

type DeleteKeyDialogProps = {
  csrf: string;
  apiKey: ApiKey;
  returnFocusRef: React.RefObject<HTMLElement | null>;
  onCancel: () => void;
  onDeleted: () => void;
};

/** Asks for no password: whoever finds a key in the wrong hands must be fast. */
function DeleteKeyDialog({ csrf, apiKey, returnFocusRef, onCancel, onDeleted }: DeleteKeyDialogProps) {
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  async function remove() {
    setSubmitting(true);
    setError("");
    try {
      const { status, body } = await deleteApiKey(csrf, apiKey.id);
      // Somebody else was faster, and the key is as gone as it should be.
      if (status === 200 || status === 404) {
        onDeleted();
        return;
      }
      setError(errorMessage(body, notDeleted));
    } catch {
      setError(notDeleted);
    }
    setSubmitting(false);
  }

  return (
    <Dialog
      title="Delete this key?"
      intro={
        <>
          <b className="key-named">{displayText(apiKey.name)}</b>{" "}
          {apiKey.expired
            ? "has expired and opens nothing. This only takes it off the list."
            : "stops working at once, wherever it is used. You cannot bring it back, but you can make a new key."}
        </>
      }
      confirmLabel="Delete"
      danger
      submitting={submitting}
      error={error}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={() => void remove()}
    />
  );
}
