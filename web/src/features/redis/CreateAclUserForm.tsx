import { FormEvent, useId, useRef, useState, type RefObject } from "react";
import type { RedisAclPreset, RedisAclQueueKind } from "../../api/redis";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import { KeyPrefixHint, PermissionFields, useCommandCatalog } from "./permissions";

type CreateAclUserFormProps = {
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onSubmit: (
    username: string,
    keyPattern: string,
    preset: RedisAclPreset,
    queueKind?: RedisAclQueueKind,
    commands?: string[],
  ) => void;
};

function suggestedKeyPattern(username: string): string {
  if (username === "") {
    return "";
  }
  return username.endsWith(":*") ? username : `${username}:*`;
}

export default function CreateAclUserForm({
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onSubmit,
}: CreateAclUserFormProps) {
  const [username, setUsername] = useState("");
  const [keyPattern, setKeyPattern] = useState("");
  const [preset, setPreset] = useState<RedisAclPreset>("cache-read-write");
  const [queueKind, setQueueKind] = useState<RedisAclQueueKind>("lists");
  const catalog = useCommandCatalog(preset === "custom");
  const prefixEdited = useRef(false);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const errorId = useId();
  const prefixHintId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  const shownError = error || catalog.error;
  const incomplete = preset === "custom" && !catalog.ready;

  function handleUsername(value: string) {
    setUsername(value);
    if (!prefixEdited.current) {
      setKeyPattern(suggestedKeyPattern(value));
    }
  }

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting || incomplete) {
      return;
    }
    if (preset === "custom") {
      onSubmit(username, keyPattern, preset, undefined, catalog.chosen);
      return;
    }
    if (preset === "queue-worker") {
      onSubmit(username, keyPattern, preset, queueKind);
      return;
    }
    onSubmit(username, keyPattern, preset);
  }

  return (
    <div className="search-backdrop acl-form-backdrop">
      <div
        ref={dialogRef}
        className="search-dialog acl-dialog acl-form"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-busy={submitting || catalog.loading}
        onKeyDown={(event) => {
          if (event.key === "Escape" && !submitting) {
            onCancel();
          }
        }}
      >
        <h2 id={titleId}>Create ACL user</h2>
        <form onSubmit={handleSubmit} autoComplete="off">
          <div className="field-stack">
            <label htmlFor="acl-create-username">Username</label>
            <input
              id="acl-create-username"
              className="identifier-input"
              name="username"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={username}
              onChange={(event) => handleUsername(event.target.value)}
              required
              readOnly={submitting}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? errorId : undefined}
            />
            <label htmlFor="acl-create-key-prefix">Key prefix</label>
            <input
              id="acl-create-key-prefix"
              className="identifier-input"
              name="key_pattern"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={keyPattern}
              onChange={(event) => {
                prefixEdited.current = true;
                setKeyPattern(event.target.value);
              }}
              required
              readOnly={submitting}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? `${prefixHintId} ${errorId}` : prefixHintId}
            />
            <KeyPrefixHint id={prefixHintId} input={keyPattern} />
          </div>
          <PermissionFields
            preset={preset}
            queueKind={queueKind}
            catalog={catalog}
            submitting={submitting}
            onPresetChange={setPreset}
            onQueueKindChange={setQueueKind}
          />
          {shownError ? (
            <p id={errorId} className="form-error" role="alert">
              {shownError}
            </p>
          ) : null}
          <div className="form-actions">
            <button
              type="submit"
              className="primary-button"
              disabled={incomplete}
              aria-disabled={submitting || undefined}
            >
              Create
            </button>
            <button
              type="button"
              className="text-button"
              onClick={() => {
                if (!submitting) {
                  onCancel();
                }
              }}
              aria-disabled={submitting || undefined}
            >
              Cancel
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
