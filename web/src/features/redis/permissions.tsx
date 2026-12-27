import { useEffect, useId, useState } from "react";
import { loadMessage } from "../../api/client";
import { fetchRedisCommands, type RedisAclPreset, type RedisAclQueueKind } from "../../api/redis";
import Icon from "../../components/icons";
import LoadProblem from "../../components/LoadProblem";
import { displayText } from "../../text/displayText";
import CommandGroups, { type CommandGroup } from "./CommandGroups";
import { commandText } from "./commandText";

export const PRESETS: { value: RedisAclPreset; label: string; purpose: string }[] = [
  {
    value: "app",
    label: "App with cache and jobs",
    purpose: "Right for most applications: cache, sessions, background jobs, live messages and locks.",
  },
  {
    value: "cache-read-write",
    label: "Cache read/write",
    purpose: "For simple caches and sessions. No job libraries, no scripts and no messages.",
  },
  {
    value: "read-only",
    label: "Read only",
    purpose: "Reads values and scans keys, and changes nothing. For dashboards and reports.",
  },
  {
    value: "queue-worker",
    label: "Queue/worker",
    purpose: "Adds and takes jobs on one kind of queue, and nothing else. For a worker you wrote yourself.",
  },
  {
    value: "custom",
    label: "Custom",
    purpose: "Runs only the commands you choose.",
  },
];

export const QUEUE_KINDS: { value: RedisAclQueueKind; label: string; purpose: string }[] = [
  { value: "lists", label: "Lists", purpose: "Pushes and pops jobs, and can wait for the next one." },
  { value: "streams", label: "Streams", purpose: "Appends entries and reads them through consumer groups." },
  { value: "sorted-sets", label: "Sorted sets", purpose: "Takes jobs by score, lowest or highest first." },
];

/** The preset in the words the forms use. A name this version does not know stays as stored. */
export function presetLabel(preset: string): string {
  return PRESETS.find((option) => option.value === preset)?.label ?? displayText(preset);
}

export function presetPurpose(preset: string, queueKind: string): string {
  const queue = preset === "queue-worker" ? QUEUE_KINDS.find((option) => option.value === queueKind) : undefined;
  return queue?.purpose ?? PRESETS.find((option) => option.value === preset)?.purpose ?? "";
}

function KeyText({ value }: { value: string }) {
  return <span className="bidi-isolate identifier">{displayText(value)}</span>;
}

/** What a Redis key pattern reaches, in words. `messages` when its channels are held to the same prefix. */
export function KeyReach({ pattern, messages = false }: { pattern: string; messages?: boolean }) {
  if (pattern === "") {
    return "No keys at all";
  }
  if (pattern === "*") {
    return "Every key";
  }
  const start = pattern.slice(0, -1);
  if (/[*?[\]\\]/.test(start)) {
    return "Keys that match this pattern";
  }
  if (!pattern.endsWith("*")) {
    return "Only the key with this name";
  }
  return (
    <>
      {messages ? "Keys and channels" : "Keys"} that start with <KeyText value={start} />
    </>
  );
}

/** The same for a prefix still being typed. The server stores every prefix as "name:*". */
export function KeyPrefixHint({ id, input }: { id: string; input: string }) {
  const prefix = input.trim().replace(/:\*$/, "").replace(/:$/, "");
  return (
    <p id={id} className="field-hint">
      This user will reach only the keys that start with{" "}
      {prefix === "" ? "this prefix." : <KeyText value={`${prefix}:`} />}
    </p>
  );
}

const missing = "the commands cannot be listed";
const nothingSelected: string[] = [];

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function parseGroups(value: unknown): CommandGroup[] | null {
  if (!Array.isArray(value)) {
    return null;
  }
  return value.flatMap((item: { id?: unknown; commands?: unknown } | null) => {
    const commands = Array.isArray(item?.commands) ? item.commands.filter((name) => typeof name === "string" && name !== "") : [];
    return typeof item?.id === "string" && commands.length > 0 ? [{ id: item.id, commands }] : [];
  });
}

export type CommandCatalog = {
  groups: CommandGroup[] | null;
  chosen: string[];
  error: string;
  loading: boolean;
  /** False until the catalog is loaded and at least one command is chosen. */
  ready: boolean;
  retry: () => void;
  choose: (commands: string[], checked: boolean) => void;
};

/** Loads the tested commands while `active`, with `initial` already chosen where the catalog has it. */
export function useCommandCatalog(active: boolean, initial: string[] = nothingSelected): CommandCatalog {
  const [groups, setGroups] = useState<CommandGroup[] | null>(null);
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!active) {
      return;
    }
    const controller = new AbortController();
    setGroups(null);
    setSelected(new Set());
    setError("");
    setLoading(true);
    fetchRedisCommands({ signal: controller.signal })
      .then((result) => {
        if (controller.signal.aborted) {
          return;
        }
        const parsed = result.status === 200 ? parseGroups(result.body.groups) : null;
        if (!parsed) {
          setError(loadMessage(result, missing));
          return;
        }
        const allowed = new Set(parsed.flatMap((group) => group.commands));
        setGroups(parsed);
        setSelected(new Set(initial.filter((command) => allowed.has(command))));
      })
      .catch((err) => {
        if (controller.signal.aborted || isAbortError(err)) {
          return;
        }
        setError(loadMessage(null, missing));
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setLoading(false);
        }
      });
    return () => {
      controller.abort();
      setLoading(false);
      setError("");
    };
  }, [active, initial, attempt]);

  const chosen = groups ? groups.flatMap((group) => group.commands).filter((command) => selected.has(command)) : [];
  return {
    groups,
    chosen,
    error,
    loading,
    ready: !loading && error === "" && chosen.length > 0,
    retry: () => setAttempt((count) => count + 1),
    choose(commands, checked) {
      setSelected((current) => {
        const next = new Set(current);
        for (const command of commands) {
          if (checked) {
            next.add(command);
          } else {
            next.delete(command);
          }
        }
        return next;
      });
    },
  };
}

type PermissionFieldsProps = {
  preset: RedisAclPreset;
  queueKind: RedisAclQueueKind;
  catalog: CommandCatalog;
  /** Commands that Redis refused, so their groups stand open. */
  wanted?: string[];
  submitting: boolean;
  onPresetChange: (preset: RedisAclPreset) => void;
  onQueueKindChange: (kind: RedisAclQueueKind) => void;
};

/** The preset as a choice between described options, then what that option still needs. */
export function PermissionFields({
  preset,
  queueKind,
  catalog,
  wanted,
  submitting,
  onPresetChange,
  onQueueKindChange,
}: PermissionFieldsProps) {
  const id = useId();
  // The controls stay focusable while a request runs, so focus is not lost.
  const locked = submitting || undefined;

  return (
    <>
      <div className="preset-field">
        <span id={`${id}-presets`} className="field-label">
          Permission preset
        </span>
        <div role="radiogroup" aria-labelledby={`${id}-presets`} className="preset-choices">
          {PRESETS.map((option) => {
            const optionId = `${id}-${option.value}`;
            return (
              <label key={option.value} className="preset-choice" htmlFor={optionId}>
                <input
                  id={optionId}
                  type="radio"
                  name="preset"
                  value={option.value}
                  checked={preset === option.value}
                  onChange={() => {
                    if (!submitting) {
                      onPresetChange(option.value);
                    }
                  }}
                  aria-disabled={locked}
                  aria-labelledby={`${optionId}-name`}
                  aria-describedby={`${optionId}-purpose`}
                />
                <span id={`${optionId}-name`} className="preset-choice-name">
                  {option.label}
                </span>
                <span id={`${optionId}-purpose`} className="preset-choice-purpose">
                  {option.purpose}
                </span>
              </label>
            );
          })}
        </div>
      </div>
      {preset === "queue-worker" ? (
        <div className="preset-field">
          <span id={`${id}-queues`} className="field-label">
            Queue type
          </span>
          <div role="radiogroup" aria-labelledby={`${id}-queues`} className="segmented">
            {QUEUE_KINDS.map((option) => (
              <label key={option.value}>
                <input
                  type="radio"
                  name="queue_kind"
                  value={option.value}
                  checked={queueKind === option.value}
                  onChange={() => {
                    if (!submitting) {
                      onQueueKindChange(option.value);
                    }
                  }}
                  aria-disabled={locked}
                />
                {option.label}
              </label>
            ))}
          </div>
          <p className="field-hint">{presetPurpose("queue-worker", queueKind)}</p>
        </div>
      ) : null}
      {preset === "custom" && catalog.loading ? (
        <p className="muted-copy" role="status">
          Loading commands.
        </p>
      ) : null}
      {preset === "custom" && catalog.error ? <LoadProblem text={catalog.error} onRetry={catalog.retry} /> : null}
      {preset === "custom" && catalog.groups ? (
        <div className="preset-field">
          <CommandGroups
            groups={catalog.groups}
            chosen={new Set(catalog.chosen)}
            open={wanted}
            locked={submitting}
            onChoose={catalog.choose}
          />
          <p className="field-hint metric" aria-live="polite">
            {catalog.chosen.length === 0
              ? "Choose at least one command."
              : `${catalog.chosen.length} of ${catalog.groups.reduce((sum, group) => sum + group.commands.length, 0)} commands chosen.`}
          </p>
        </div>
      ) : null}
    </>
  );
}

/** More of them than this stand behind a click, so that what is below them stays near. */
const fewCommands = 40;

/** What a user or a preset may run. */
export function Commands({ values }: { values: string[] }) {
  if (values.length === 0) {
    return <p className="muted-copy">No commands.</p>;
  }
  if (values.length <= fewCommands) {
    return <CommandList values={values} />;
  }
  return (
    <details className="open-more all-commands">
      <summary>
        <Icon name="chevron-right" size={16} />
        Show all commands
      </summary>
      <CommandList values={values} />
    </details>
  );
}

export function CommandList({ values }: { values: string[] }) {
  return (
    <ul className="rule-list">
      {values.map((value, index) => (
        <li key={`${value}-${index}`}>
          <span className="bidi-isolate identifier">{commandText(value)}</span>
        </li>
      ))}
    </ul>
  );
}

export function commandCount(count: number): string {
  return count === 1 ? "1 command" : `${count} commands`;
}
