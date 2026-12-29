import { useEffect, useRef, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchKeyGroups, type KeyGroups } from "../../api/redisKeys";
import Icon, { EngineMark } from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import { confirmLeave } from "../../components/leaveGuard";
import NameText from "../../components/NameText";
import { namesFade } from "../../components/ItemStrip";
import type { SectionId } from "../../nav";
import { displayText } from "../../text/displayText";
import { countOf, formatCount } from "../../text/formatCount";
import IndexList from "../data/IndexList";
import { useChangeSwitches } from "../data/useChangeSwitches";
import { allKeys, type KeysPlace } from "./keysPlace";
import KeyList from "./KeyList";
import KeyView from "./KeyView";

const missing = "your keys cannot be shown";

/** `storefront:session:` → `storefront:`, `storefront:session:`. */
function steps(prefix: string): Array<{ prefix: string; label: string }> {
  const parts = prefix.split(":").slice(0, -1);
  return parts.map((part, index) => ({ prefix: `${parts.slice(0, index + 1).join(":")}:`, label: `${part}:` }));
}

/**
 * What the apps store in Redis. Names are grouped at their colons: the groups are
 * the index on top, and the keys of the chosen group stand below it.
 */
export default function KeysPage({
  csrf,
  start = allKeys,
  onOpened,
  onNavigate = () => {},
}: {
  csrf: string;
  start?: KeysPlace;
  /** What is open now, for the way back. */
  onOpened?: (place: KeysPlace) => void;
  onNavigate?: (section: SectionId) => void;
}) {
  /** The group whose inner groups the index shows. */
  const [level, setLevel] = useState(start.level);
  /** A group without inner groups: the index stays, with this one chosen in it. */
  const [leaf, setLeaf] = useState(start.leaf);
  const [groups, setGroups] = useState<KeyGroups | null>(null);
  const [error, setError] = useState("");
  const [openKey, setOpenKey] = useState(start.openKey);
  const [version, setVersion] = useState(0);
  const permissions = useChangeSwitches(csrf);
  const abortRef = useRef<AbortController | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);
  const pathRef = useRef<HTMLOListElement | null>(null);
  const groupsRef = useRef<HTMLElement | null>(null);
  /** The open key was changed, so the list below it is out of date. */
  const keyChanged = useRef(false);
  const returnToList = useRef(false);
  const goToGroups = useRef(false);

  const prefix = leaf ?? level;

  async function loadGroups(at: string) {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setError("");
    try {
      const result = await fetchKeyGroups(at, { signal: controller.signal });
      if (controller.signal.aborted) {
        return;
      }
      if (result.status === 200 && Array.isArray(result.body.groups)) {
        setGroups({
          prefix: at,
          groups: result.body.groups,
          single: result.body.single ?? 0,
          scanned: result.body.scanned ?? 0,
          db_size: result.body.db_size ?? 0,
          complete: result.body.complete !== false,
        });
        return;
      }
      setGroups(null);
      setError(loadMessage(result, missing));
    } catch {
      if (!controller.signal.aborted) {
        setGroups(null);
        setError(loadMessage(null, missing));
      }
    }
  }

  useEffect(() => {
    void loadGroups(level);
    return () => abortRef.current?.abort();
  }, [level]);

  // What was seen of the value is not part of the place.
  // eslint-disable-next-line react-hooks/exhaustive-deps -- onOpened only keeps the place
  useEffect(() => onOpened?.({ level, leaf, openKey: openKey && { ...openKey, preview: null } }), [level, leaf, openKey]);

  // The group that was chosen gives way to the ones in it, so focus goes to those.
  useEffect(() => {
    if (goToGroups.current) {
      goToGroups.current = false;
      (groupsRef.current ?? listRef.current?.querySelector<HTMLElement>("section"))?.focus({ preventScroll: true });
    }
  }, [level]);

  // A long path shows its end, which is where the reader is. A last step that is longer than the strip begins at its start.
  useEffect(() => {
    const strip = pathRef.current;
    const last = strip?.lastElementChild;
    if (strip && last) {
      strip.scrollLeft = strip.scrollWidth;
      strip.scrollLeft += Math.min(0, last.getBoundingClientRect().left - strip.getBoundingClientRect().left - namesFade);
    }
  }, [prefix, openKey]);

  // Back from a key to the row it was opened from.
  useEffect(() => {
    if (openKey === null && returnToList.current) {
      returnToList.current = false;
      const list = listRef.current;
      (list?.querySelector<HTMLElement>('tbody [data-cell][tabindex="0"]') ?? list?.querySelector("section"))?.focus();
    }
  }, [openKey]);

  function goTo(next: { level: string; leaf: string | null }) {
    confirmLeave(() => {
      if (openKey && !keyChanged.current && next.level === level && next.leaf === leaf) {
        returnToList.current = true;
        setOpenKey(null);
        return;
      }
      keyChanged.current = false;
      setOpenKey(null);
      if (next.level !== level) {
        setGroups(null);
        goToGroups.current = true;
      }
      setLevel(next.level);
      setLeaf(next.leaf);
      setVersion((value) => value + 1);
    });
  }

  function refresh() {
    confirmLeave(() => {
      setVersion((value) => value + 1);
      void loadGroups(level);
    });
  }

  function openGroup(name: string) {
    const group = groups?.groups.find((item) => item.prefix === name);
    goTo(group?.deeper ? { level: name, leaf: null } : { level, leaf: name });
  }

  const path = steps(openKey ? openKey.name : prefix);
  const about =
    groups === null
      ? null
      : groups.complete
        ? null
        : `counted in ${formatCount(groups.scanned)} of ${countOf(groups.db_size, "key")}`;
  const empty = groups !== null && groups.complete && level === "" && groups.db_size === 0;

  return (
    <article className="keys-page">
      <header className="page-header">
        <div className="page-header-row">
          <div className="page-header-copy">
            <h1>Keys</h1>
            {openKey ? null : <p>What your apps store in Redis, grouped by the start of the name.</p>}
          </div>
          <button type="button" className="text-button" onClick={refresh}>
            <Icon name="refresh" size={16} />
            Refresh
          </button>
        </div>
      </header>
      {permissions.dialog}
      {error ? (
        <LoadProblem text={error} onRetry={() => void loadGroups(level)} />
      ) : empty ? (
        <div className="empty-state">
          <EngineMark service="redis" size={32} />
          <h2>Redis holds no keys yet.</h2>
          <p className="muted-copy">
            <button type="button" className="doc-link" onClick={() => onNavigate("redis")}>
              Create an ACL user
            </button>{" "}
            and give your app its connection URL. What the app stores then appears here.
          </p>
        </div>
      ) : (
        <div className="data-browser">
          {prefix !== "" || openKey ? (
            <nav className="strip key-path" aria-label="Key group">
              <button
                type="button"
                className="text-button quiet-button strip-back"
                onClick={() => goTo({ level: "", leaf: null })}
              >
                <Icon name="arrow-left" size={16} />
                All keys
              </button>
              {/* An open key says its own name below, so the path ends at its group. */}
              <ol ref={pathRef} className="strip-names">
                {path.map((step, index) => (
                  <li key={step.prefix}>
                    <button
                      type="button"
                      className="strip-name identifier"
                      aria-current={index === path.length - 1 && !openKey ? "true" : undefined}
                      onClick={() => goTo(step.prefix === leaf ? { level, leaf } : { level: step.prefix, leaf: null })}
                    >
                      {displayText(step.label)}
                    </button>
                  </li>
                ))}
              </ol>
            </nav>
          ) : null}
          {openKey ? null : groups === null || groups.groups.length > 0 ? (
            <IndexList
              key={level}
              title="Groups"
              of={level}
              regionRef={groupsRef}
              about={about}
              items={
                groups === null
                  ? null
                  : groups.groups.map((group) => ({
                      key: group.prefix,
                      name: group.prefix,
                      content: <NameText value={group.prefix.slice(level.length)} />,
                      count: group.count.toLocaleString("en-US"),
                      current: group.prefix === leaf,
                      fixed: group.printable === false,
                    }))
              }
              onSelect={openGroup}
            />
          ) : null}
          {openKey ? (
            <div className="sheet-place">
              <KeyView
                key={openKey.id}
                csrf={csrf}
                item={openKey}
                refreshKey={version}
                permissions={permissions}
                onChanged={() => {
                  keyChanged.current = true;
                }}
                onGone={() => {
                  keyChanged.current = false;
                  returnToList.current = true;
                  setOpenKey(null);
                  setVersion((value) => value + 1);
                  void loadGroups(level);
                }}
              />
            </div>
          ) : null}
          <div ref={listRef} hidden={openKey !== null}>
            <KeyList
              key={`${version} ${prefix}`}
              csrf={csrf}
              prefix={prefix}
              permissions={permissions}
              onOpen={setOpenKey}
              onDeleted={() => void loadGroups(level)}
            />
          </div>
        </div>
      )}
    </article>
  );
}
