import { useEffect, useState } from "react";
import { fetchRedisPresets, type RedisAclPreset, type RedisAclQueueKind } from "../../api/redis";
import { commandCount, CommandList, PRESETS, presetLabel, presetPurpose, QUEUE_KINDS } from "./permissions";

const sessionExpired = "Your session has expired. Sign in again to continue.";
const presetsUnavailable = "Permission presets are unavailable.";

type CatalogRow = {
  preset: Exclude<RedisAclPreset, "custom">;
  queueKind?: RedisAclQueueKind;
  commands: string[];
};

type View =
  | { kind: "loading" }
  | { kind: "session_expired" }
  | { kind: "unavailable" }
  | { kind: "ok"; rows: CatalogRow[] };

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (value == null || typeof value !== "object") {
    return null;
  }
  return value as Record<string, unknown>;
}

function namedPreset(value: unknown): Exclude<RedisAclPreset, "custom"> | null {
  if (value === "cache-read-write" || value === "read-only" || value === "queue-worker") {
    return value;
  }
  return null;
}

function namedQueueKind(value: unknown): RedisAclQueueKind | undefined {
  if (value === "lists" || value === "streams" || value === "sorted-sets") {
    return value;
  }
  return undefined;
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) {
    return [];
  }
  return value.filter((item): item is string => typeof item === "string");
}

function parseCatalog(raw: unknown): CatalogRow[] | null {
  if (!Array.isArray(raw)) {
    return null;
  }
  const rows: CatalogRow[] = [];
  for (const item of raw) {
    const record = asRecord(item);
    if (!record) {
      continue;
    }
    const preset = namedPreset(record.preset);
    if (!preset) {
      continue;
    }
    rows.push({
      preset,
      queueKind: preset === "queue-worker" ? namedQueueKind(record.queue_kind) : undefined,
      commands: stringList(record.commands),
    });
  }
  return rows;
}

function Commands({ values }: { values: string[] }) {
  return values.length === 0 ? <p className="muted-copy">No commands.</p> : <CommandList values={values} />;
}

function PresetHead({ preset, count }: { preset: CatalogRow["preset"]; count?: number }) {
  return (
    <div className="preset-head">
      <h2>{presetLabel(preset)}</h2>
      <p>{PRESETS.find((option) => option.value === preset)?.purpose}</p>
      {count === undefined ? null : <p className="metric">{commandCount(count)}</p>}
    </div>
  );
}

function CatalogSections({ rows }: { rows: CatalogRow[] }) {
  const named = rows.filter((row) => row.preset !== "queue-worker");
  const queues = rows.filter((row) => row.preset === "queue-worker");
  return (
    <div className="preset-catalog">
      {named.map((row, index) => (
        <section key={`${row.preset}-${index}`} className="preset-row">
          <PresetHead preset={row.preset} count={row.commands.length} />
          <Commands values={row.commands} />
        </section>
      ))}
      {queues.length > 0 ? (
        <section className="preset-row">
          <PresetHead preset="queue-worker" />
          <div className="preset-queues">
            {queues.map((row, index) => {
              const queue = QUEUE_KINDS.find((option) => option.value === row.queueKind);
              return (
                <div key={`${row.queueKind ?? ""}-${index}`}>
                  <div className="preset-queue-head">
                    {queue ? <h3>{queue.label}</h3> : null}
                    {queue ? <p>{presetPurpose(row.preset, queue.value)}</p> : null}
                    <p className="metric">{commandCount(row.commands.length)}</p>
                  </div>
                  <Commands values={row.commands} />
                </div>
              );
            })}
          </div>
        </section>
      ) : null}
    </div>
  );
}

function CatalogSkeleton() {
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading presets.
      </p>
      <div className="preset-catalog preset-catalog-loading" aria-hidden="true">
        {["a", "b", "c"].map((key) => (
          <div key={key} className="preset-row">
            <div className="preset-head">
              <span className="loading-line" />
              <span className="loading-line" />
            </div>
            <div>
              <span className="loading-line" />
              <span className="loading-line" />
              <span className="loading-line" />
              <span className="loading-line" />
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

export default function PresetsPage() {
  const [view, setView] = useState<View>({ kind: "loading" });

  useEffect(() => {
    const controller = new AbortController();
    fetchRedisPresets({ signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 401) {
          setView({ kind: "session_expired" });
          return;
        }
        if (result.status === 200) {
          const rows = parseCatalog(result.body.presets);
          if (rows && rows.length > 0) {
            setView({ kind: "ok", rows });
            return;
          }
        }
        setView({ kind: "unavailable" });
      })
      .catch((err) => {
        if (controller.signal.aborted || isAbortError(err)) {
          return;
        }
        setView({ kind: "unavailable" });
      });
    return () => {
      controller.abort();
    };
  }, []);

  const alertCopy =
    view.kind === "session_expired" ? sessionExpired : view.kind === "unavailable" ? presetsUnavailable : "";

  return (
    <article>
      <header className="page-header page-header-redis">
        <h1>Permission presets</h1>
        <p>An ACL user runs the commands of its preset and no others.</p>
      </header>
      {alertCopy ? (
        <p className="form-warning" role="alert">
          {alertCopy}
        </p>
      ) : null}
      {view.kind === "loading" ? <CatalogSkeleton /> : null}
      {view.kind === "ok" ? <CatalogSections rows={view.rows} /> : null}
    </article>
  );
}
