import { useEffect, useId, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { loadMessage } from "../../api/client";
import { fetchSearch, type SearchGroup } from "../../api/search";
import { filterDocs, filterNav, type SectionId } from "../../nav";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import Icon, { EngineMark } from "../icons";
import { displayText } from "../../text/displayText";
import { useServerSystem } from "../../serverSystem";

type NavigationSearchProps = {
  open: boolean;
  onClose: () => void;
  onSelect: (id: SectionId) => void;
  onSelectDatabase: (name: string) => void;
  onSelectAclUser: (name: string) => void;
  onSelectArticle: (id: string, place?: string) => void;
  restoreFocusRef: RefObject<HTMLButtonElement | null>;
};

const debounceMs = 200;
const maxQueryRunes = 128;
/** An error that somebody pasted is longer than any name. The documentation is searched in the browser, so it takes more. */
const maxErrorLength = 1000;
const missing = "only pages of this console are found";

function queryRuneCount(value: string): number {
  return Array.from(value).length;
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function groupById(groups: SearchGroup[] | null, id: string): SearchGroup | undefined {
  return groups?.find((group) => group.id === id);
}

function isNotConfiguredStatus(status: string | undefined): boolean {
  return status === "not_configured" || status === "not_implemented";
}

function resultCountText(
  pages: number,
  databases: number,
  aclUsers: number,
  emptyQuery: boolean,
  tooLong: boolean,
): string {
  if (emptyQuery) {
    return "Type at least one character to search.";
  }
  if (tooLong) {
    return "Query is too long.";
  }
  const total = pages + databases + aclUsers;
  if (total === 0) {
    return "Nothing matches. Try the name of a page, database or ACL user.";
  }
  const kinds = [pages > 0, databases > 0, aclUsers > 0].filter(Boolean).length;
  if (kinds === 1) {
    if (pages > 0) {
      return pages === 1 ? "1 matching page." : `${pages} matching pages.`;
    }
    if (databases > 0) {
      return databases === 1 ? "1 matching database." : `${databases} matching databases.`;
    }
    return aclUsers === 1 ? "1 matching ACL user." : `${aclUsers} matching ACL users.`;
  }
  return total === 1 ? "1 matching result." : `${total} matching results.`;
}

export default function NavigationSearch({
  open,
  onClose,
  onSelect,
  onSelectDatabase,
  onSelectAclUser,
  onSelectArticle,
  restoreFocusRef,
}: NavigationSearchProps) {
  const system = useServerSystem();
  const [query, setQuery] = useState("");
  const [groups, setGroups] = useState<SearchGroup[] | null>(null);
  const [resourceError, setResourceError] = useState("");
  const [searching, setSearching] = useState(false);
  const inputId = useId();
  const countId = useId();
  const dialogRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useFocusTrap(dialogRef, open, restoreFocusRef);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setGroups(null);
      setResourceError("");
      setSearching(false);
    }
  }, [open]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const trimmed = query.trim();
    const runes = queryRuneCount(trimmed);
    setGroups(null);
    setResourceError("");
    if (runes < 1 || runes > maxQueryRunes) {
      setSearching(false);
      return;
    }
    setSearching(true);
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      fetchSearch(trimmed, { signal: controller.signal })
        .then((result) => {
          if (controller.signal.aborted) {
            return;
          }
          if (result.status === 200 && Array.isArray(result.body.groups)) {
            setGroups(result.body.groups);
            setResourceError("");
            return;
          }
          setGroups(null);
          setResourceError(loadMessage(result, missing));
        })
        .catch((err) => {
          if (controller.signal.aborted || isAbortError(err)) {
            return;
          }
          setGroups(null);
          setResourceError(loadMessage(null, missing));
        })
        .finally(() => {
          if (!controller.signal.aborted) {
            setSearching(false);
          }
        });
    }, debounceMs);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [open, query]);

  if (!open) {
    return null;
  }

  const trimmed = query.trim();
  const runes = queryRuneCount(trimmed);
  const longerThanNames = runes > maxQueryRunes;
  const navResults = longerThanNames ? [] : filterNav(query).filter((entry) => entry.group !== "Documentation");
  const docNavHits = longerThanNames ? [] : filterNav(query).filter((entry) => entry.group === "Documentation");
  const docArticleHits = filterDocs(query.slice(0, maxErrorLength), system);
  const tooLong = longerThanNames && docArticleHits.length === 0;
  const postgres = groupById(groups, "postgres_databases");
  const postgresHits = (postgres?.hits ?? []).filter(
    (hit) => hit.type === "postgres_database" && typeof hit.label === "string" && hit.label !== "",
  );
  const redis = groupById(groups, "redis_acl_users");
  const redisHits = (redis?.hits ?? []).filter(
    (hit) => hit.type === "redis_acl_user" && typeof hit.label === "string" && hit.label !== "",
  );
  const pageCount = navResults.length + docNavHits.length + docArticleHits.length;
  const countText = resultCountText(pageCount, postgresHits.length, redisHits.length, trimmed === "", tooLong);
  const statusText =
    searching && pageCount + postgresHits.length + redisHits.length === 0
      ? "Searching."
      : searching
        ? `Searching. ${countText}`
        : countText;

  function activateDatabase(name: string) {
    onSelectDatabase(name);
    onClose();
  }

  function activateAclUser(name: string) {
    onSelectAclUser(name);
    onClose();
  }

  function activateSection(id: SectionId) {
    onSelect(id);
    onClose();
  }

  function activateArticle(id: string, place?: string) {
    onSelectArticle(id, place);
    onClose();
  }

  function onDialogKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") {
      return;
    }
    const root = dialogRef.current;
    if (!root) {
      return;
    }
    const results = Array.from(root.querySelectorAll<HTMLButtonElement>("[data-search-result]"));
    if (results.length === 0) {
      return;
    }
    const current = document.activeElement;
    const index = results.indexOf(current as HTMLButtonElement);
    if (event.key === "ArrowDown") {
      event.preventDefault();
      if (index === -1) {
        results[0].focus();
        return;
      }
      results[Math.min(index + 1, results.length - 1)].focus();
      return;
    }
    event.preventDefault();
    if (index <= 0) {
      inputRef.current?.focus();
      return;
    }
    results[index - 1].focus();
  }

  return (
    <div className="search-backdrop palette-backdrop" role="presentation" onClick={onClose}>
      <div
        ref={dialogRef}
        className="search-dialog palette"
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${inputId}-label`}
        onClick={(event) => event.stopPropagation()}
        onKeyDown={onDialogKeyDown}
      >
        <p id={`${inputId}-label`} className="visually-hidden">
          Search
        </p>
        <div className="palette-field">
          <Icon name="search" size={20} />
          <input
          ref={inputRef}
          id={inputId}
          className="search-input"
          autoCapitalize="none"
          spellCheck={false}
          autoCorrect="off"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder="Page, database, ACL user"
          aria-label="Search pages, databases, and ACL users"
          aria-describedby={countId}
          aria-invalid={tooLong || undefined}
          />
          <button type="button" className="icon-button" aria-label="Close search" title="Close search" onClick={onClose}>
            <Icon name="close" />
          </button>
        </div>
        <p id={countId} className="search-hint" role="status" aria-live="polite">
          {statusText}
        </p>
        {resourceError ? (
          <p className="form-warning" role="alert">
            {resourceError}
          </p>
        ) : null}
        {trimmed !== "" && !tooLong ? (
          <div className="search-groups">
            <section className="search-group" aria-label="PostgreSQL databases">
              <p className="search-group-name">PostgreSQL databases</p>
              {postgres?.status === "unavailable" ? (
                <p className="form-warning">PostgreSQL did not answer.</p>
              ) : null}
              {postgres?.status === "not_configured" ? (
                <p className="not-connected">
                  <span className="warning-mark" aria-hidden="true">
                    !
                  </span>
                  Not set up
                </p>
              ) : null}
              {postgres?.truncated ? <p className="search-hint">There are more. Type more letters.</p> : null}
              {postgresHits.length > 0 ? (
                <ul className="search-results">
                  {postgresHits.map((hit) => {
                    const name = hit.label ?? "";
                    return (
                      <li key={hit.id ?? name}>
                        <button
                          type="button"
                          className="nav-result nav-result-postgres"
                          data-search-result=""
                          onClick={() => activateDatabase(name)}
                        >
                          <EngineMark service="postgres" />
                          <span className="bidi-isolate identifier">{displayText(name)}</span>
                          <span className="nav-result-group">PostgreSQL databases</span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              ) : null}
            </section>
            <section className="search-group" aria-label="Redis ACL users">
              <p className="search-group-name">Redis ACL users</p>
              {redis?.status === "unavailable" ? (
                <p className="form-warning">Redis did not answer.</p>
              ) : null}
              {isNotConfiguredStatus(redis?.status) ? (
                <p className="not-connected">
                  <span className="warning-mark" aria-hidden="true">
                    !
                  </span>
                  Not set up
                </p>
              ) : null}
              {redis?.truncated ? <p className="search-hint">There are more. Type more letters.</p> : null}
              {redisHits.length > 0 ? (
                <ul className="search-results">
                  {redisHits.map((hit) => {
                    const name = hit.label ?? "";
                    return (
                      <li key={hit.id ?? name}>
                        <button
                          type="button"
                          className="nav-result nav-result-redis"
                          data-search-result=""
                          onClick={() => activateAclUser(name)}
                        >
                          <EngineMark service="redis" />
                          <span className="bidi-isolate identifier">{displayText(name)}</span>
                          <span className="nav-result-group">Redis ACL users</span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              ) : null}
            </section>
            <section className="search-group" aria-label="Navigation">
              <p className="search-group-name">Navigation</p>
              {navResults.length > 0 ? (
                <ul className="search-results">
                  {navResults.map((entry) => (
                    <li key={entry.id}>
                      <button
                        type="button"
                        className={entry.service ? `nav-result nav-result-${entry.service}` : "nav-result"}
                        data-search-result=""
                        onClick={() => activateSection(entry.id)}
                      >
                        <Icon name={entry.icon} />
                        <span>{entry.label}</span>
                        {entry.group === entry.label ? null : <span className="nav-result-group">{entry.group}</span>}
                      </button>
                    </li>
                  ))}
                </ul>
              ) : null}
            </section>
            <section className="search-group" aria-label="Documentation">
              <p className="search-group-name">Documentation</p>
              {docNavHits.length > 0 || docArticleHits.length > 0 ? (
                <ul className="search-results">
                  {docNavHits.map((entry) => (
                    <li key={entry.id}>
                      <button
                        type="button"
                        className="nav-result"
                        data-search-result=""
                        onClick={() => activateSection(entry.id)}
                      >
                        <Icon name={entry.icon} />
                        <span>{entry.label}</span>
                      </button>
                    </li>
                  ))}
                  {docArticleHits.map((hit) => (
                    <li key={`${hit.id} ${hit.place ?? ""}`}>
                      <button
                        type="button"
                        className="nav-result"
                        data-search-result=""
                        onClick={() => activateArticle(hit.id, hit.place)}
                      >
                        <Icon name={hit.within === "Command" ? "terminal" : "docs"} />
                        <span>{hit.title}</span>
                        <span className="nav-result-group">{hit.within}</span>
                      </button>
                    </li>
                  ))}
                </ul>
              ) : null}
            </section>
          </div>
        ) : null}
      </div>
    </div>
  );
}
