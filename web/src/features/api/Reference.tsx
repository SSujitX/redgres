import {
  memo,
  useCallback,
  useDeferredValue,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { fetchOpenApi, openApiPath } from "../../api/apiKeys";
import type { ChangeKind } from "../../api/settings";
import BreakAfter from "../../components/BreakAfter";
import Icon from "../../components/icons";
import type { SectionId } from "../../nav";
import { countOf } from "../../text/formatCount";
import { permissions } from "../data/useChangeSwitches";
import { CopyBlock } from "../docs/CommandLine";
import ApiFrame from "./ApiFrame";
import { curl, thisSystem } from "./clientSettings";
import { readOpenApi, type Field, type Operation } from "./openapi";
import { rightsText } from "./rights";

const notLoaded = "The reference could not be loaded. Try again.";

const areas = [
  { id: "PostgreSQL", label: "PostgreSQL", title: "PostgreSQL" },
  { id: "Redis", label: "Redis", title: "Redis" },
  { id: "Server", label: "Server", title: "Server" },
  { id: "Console", label: "Console", title: "Only in the console" },
];

const places: Record<Field["place"], string> = {
  path: "in the path",
  address: "after the ? in the address",
  body: "in the body",
};

function rightOf(operation: Operation): string {
  if (operation.consoleOnly) {
    return "Console only";
  }
  if (operation.capabilities.length === 0) {
    return "Needs no key";
  }
  return operation.capabilities.every((capability) => capability === "platform.read")
    ? "Every key"
    : rightsText(operation.capabilities);
}

const holdsPassword = "The answer holds a password in plain text.";
const switchLabel = (operation: Operation) =>
  permissions[operation.changeSwitch as ChangeKind]?.label ?? operation.changeSwitch;

/** Everything the page shows of a call, so that Search finds it by any of these words. */
function textOf(operation: Operation): string {
  return [
    operation.id,
    operation.area,
    operation.summary,
    rightOf(operation),
    operation.description,
    operation.consoleOnly,
    ...(operation.secret && !operation.consoleOnly ? [holdsPassword] : []),
    ...(operation.changeSwitch ? [`Switch ${switchLabel(operation)}, under System, must be on`] : []),
    ...(operation.tool ? [`MCP tool ${operation.tool}`] : []),
    ...operation.fields.flatMap((field) => [field.name, field.about, field.accepts, places[field.place]]),
    ...(operation.consoleOnly ? [] : [operation.call.path, JSON.stringify(operation.call.body) ?? ""]),
  ]
    .join("\n")
    .toLowerCase();
}

export default function Reference({ onNavigate }: { onNavigate: (id: SectionId) => void }) {
  const id = useId();
  const [document, setDocument] = useState<{ base: string; operations: Operation[] } | null>(null);
  const [failed, setFailed] = useState(false);
  const [version, setVersion] = useState(0);
  const [query, setQuery] = useState("");
  const [area, setArea] = useState("");
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const listRef = useRef<HTMLDivElement>(null);
  // Typing stays quick, because the long list follows when there is time.
  const search = useDeferredValue(query);

  useEffect(() => {
    const controller = new AbortController();
    setFailed(false);
    fetchOpenApi(controller.signal).then(
      ({ status, body }) => {
        if (controller.signal.aborted) {
          return;
        }
        const operations = status === 200 ? readOpenApi(body) : null;
        if (operations) {
          const base = (body as { servers?: { url?: string }[] }).servers?.[0]?.url ?? window.location.origin;
          setDocument({ base, operations });
        } else {
          setFailed(true);
        }
      },
      () => {
        if (!controller.signal.aborted) {
          setFailed(true);
        }
      },
    );
    return () => controller.abort();
  }, [version]);

  const searchable = useMemo(
    () =>
      (document?.operations ?? []).map((operation) => ({
        operation,
        name: `${operation.id}\n${operation.summary}`.toLowerCase(),
        text: textOf(operation),
      })),
    [document],
  );
  const found = useMemo(() => {
    const words = search.trim().toLowerCase().split(/\s+/).filter(Boolean);
    const inText = searchable.filter(
      ({ operation, text }) => (area === "" || operation.area === area) && words.every((word) => text.includes(word)),
    );
    // Calls that are named so come before those that only mention it.
    const named = inText.filter(({ name }) => words.every((word) => name.includes(word)));
    return [...named, ...inText.filter((hit) => !named.includes(hit))].map(({ operation }) => operation);
  }, [searchable, search, area]);

  const toggle = useCallback((operation: string) => {
    setOpen((current) => {
      const next = new Set(current);
      if (!next.delete(operation)) {
        next.add(operation);
      }
      return next;
    });
  }, []);

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!(event.target instanceof HTMLElement) || !event.target.matches(".operation-row")) {
      return;
    }
    const rows = [...(listRef.current?.querySelectorAll<HTMLElement>(".operation-row") ?? [])];
    const at = rows.indexOf(event.target);
    const to = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: rows.length - 1 }[event.key];
    if (to !== undefined && rows[to]) {
      event.preventDefault();
      rows[to].focus();
    }
  }

  return (
    <ApiFrame
      view="api-reference"
      onNavigate={onNavigate}
      action={
        <a className="text-button" href={openApiPath} download="redgres-openapi.json">
          <Icon name="save" size={16} />
          Save the OpenAPI file
        </a>
      }
    >
      {failed ? (
        <div className="api-problem">
          <p className="form-warning" role="alert">
            {notLoaded}
          </p>
          <button type="button" className="text-button" onClick={() => setVersion((current) => current + 1)}>
            Try again
          </button>
        </div>
      ) : document === null ? (
        <>
          <p className="visually-hidden" role="status">
            Loading the reference.
          </p>
          <div className="operation-skeleton" aria-hidden="true">
            {Array.from({ length: 8 }, (_, index) => (
              <span key={index} className="loading-line" />
            ))}
          </div>
        </>
      ) : (
        <>
          <div className="reference-tools">
            <div className="field-stack">
              <label className="visually-hidden" htmlFor={`${id}-search`}>
                Search the reference
              </label>
              <input
                id={`${id}-search`}
                type="search"
                placeholder="Search, such as rows or password"
                autoComplete="off"
                spellCheck={false}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
            </div>
            <fieldset className="segmented">
              <legend className="visually-hidden">Part of the server</legend>
              {[{ id: "", label: "All" }, ...areas].map((item) => (
                <label key={item.id}>
                  <input type="radio" name={`${id}-area`} checked={area === item.id} onChange={() => setArea(item.id)} />
                  {item.label}
                </label>
              ))}
            </fieldset>
            <p className="muted-copy metric" role="status">
              {countOf(found.length, "call")}
            </p>
          </div>
          {found.length === 0 ? <p>Nothing matches. Try another word, or look in All.</p> : null}
          <div ref={listRef} className="reference-list" onKeyDown={onKeyDown}>
            {areas.map((item) => {
              const operations = found.filter((operation) => operation.area === item.id);
              if (operations.length === 0) {
                return null;
              }
              // The console alone: calls with the same reason stand together below it.
              const reasons = [...new Set(operations.map((operation) => operation.consoleOnly))];
              return (
                <section key={item.id} className="api-section" aria-labelledby={`${id}-${item.id}`}>
                  <h2 id={`${id}-${item.id}`}>{item.title}</h2>
                  {reasons.map((reason) => (
                    <div key={reason} className="operation-group">
                      {reason ? <p className="muted-copy">{reason}</p> : null}
                      <ul>
                        {operations
                          .filter((operation) => operation.consoleOnly === reason)
                          .map((operation) => (
                            <OperationRow
                              key={operation.id}
                              operation={operation}
                              base={document.base}
                              open={open.has(operation.id)}
                              onToggle={toggle}
                            />
                          ))}
                      </ul>
                    </div>
                  ))}
                </section>
              );
            })}
          </div>
        </>
      )}
    </ApiFrame>
  );
}

type OperationRowProps = {
  operation: Operation;
  base: string;
  open: boolean;
  onToggle: (id: string) => void;
};

const OperationRow = memo(function OperationRow({ operation, base, open, onToggle }: OperationRowProps) {
  const id = useId();
  return (
    <li>
      <button
        type="button"
        className="operation-row"
        aria-expanded={open}
        aria-controls={open ? id : undefined}
        onClick={() => onToggle(operation.id)}
      >
        <span className="operation-method">{operation.method}</span>{" "}
        <span className="operation-what">
          <span>{operation.summary}</span> <span className="identifier">
            <BreakAfter mark="/" text={operation.path} />
          </span>
        </span>{" "}
        <span className="operation-right">{rightOf(operation)}</span>
        <Icon name="chevron-right" size={14} />
      </button>
      {open ? (
        <div id={id} className="operation-body">
          <OperationDetails operation={operation} base={base} />
        </div>
      ) : null}
    </li>
  );
});

function OperationDetails({ operation, base }: { operation: Operation; base: string }) {
  const { fields, changeSwitch, tool, secret, consoleOnly } = operation;
  return (
    <>
      {operation.description ? <p>{operation.description}</p> : null}
      {secret && !consoleOnly ? <p>{holdsPassword}</p> : null}
      {changeSwitch || tool ? (
        <dl className="operation-facts">
          {changeSwitch ? (
            <div>
              <dt>Switch</dt>
              <dd>{switchLabel(operation)}, under System, must be on</dd>
            </div>
          ) : null}
          {tool ? (
            <div>
              <dt>MCP tool</dt>
              <dd className="identifier">{tool}</dd>
            </div>
          ) : null}
        </dl>
      ) : null}
      {fields.length > 0 ? (
        <dl className="operation-fields">
          {fields.map((field) => (
            <div key={`${field.place} ${field.name}`}>
              <dt>
                <span className="identifier">{field.name}</span>
                <span>{field.required ? "required" : "optional"}</span>
              </dt>
              <dd>
                {field.about ? <span>{field.about}</span> : null}
                <span className="muted-copy">
                  {field.accepts}, {places[field.place]}
                </span>
              </dd>
            </div>
          ))}
        </dl>
      ) : null}
      {consoleOnly ? null : (
        <>
          <p className="operation-example">
            {thisSystem() === "unix"
              ? "Example for a shell on macOS or Linux"
              : operation.call.body === undefined
                ? "Example for PowerShell"
                : "Example for PowerShell. Its first line lets letters such as \u00fc arrive as they are."}
          </p>
          <CopyBlock name={`Example: ${operation.summary}`} text={curl(thisSystem(), base.startsWith("https:") ? "domain" : "ssh", base, operation.call)} />
        </>
      )}
    </>
  );
}
