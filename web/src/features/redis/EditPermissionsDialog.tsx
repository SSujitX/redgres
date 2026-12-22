import { FormEvent, useId, useRef, useState, type RefObject } from "react";
import type { RedisAclPreset, RedisAclQueueKind } from "../../api/redis";
import { useFocusTrap } from "../../hooks/useFocusTrap";
import { displayText } from "../../text/displayText";
import { KeyPrefixHint, PermissionFields, useCommandCatalog } from "./permissions";

type EditPermissionsDialogProps = {
  username: string;
  keyPattern: string;
  preset: RedisAclPreset;
  queueKind: RedisAclQueueKind;
  inspectCommands: string[];
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onSubmit: (
    keyPattern: string,
    preset: RedisAclPreset,
    queueKind?: RedisAclQueueKind,
    commands?: string[],
  ) => void;
};

export default function EditPermissionsDialog({
  username,
  keyPattern: initialKeyPattern,
  preset: initialPreset,
  queueKind: initialQueueKind,
  inspectCommands,
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onSubmit,
}: EditPermissionsDialogProps) {
  const [keyPattern, setKeyPattern] = useState(initialKeyPattern);
  const [preset, setPreset] = useState<RedisAclPreset>(initialPreset);
  const [queueKind, setQueueKind] = useState<RedisAclQueueKind>(initialQueueKind);
  const catalog = useCommandCatalog(preset === "custom", inspectCommands);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const titleId = useId();
  const errorId = useId();
  const prefixHintId = useId();
  useFocusTrap(dialogRef, true, returnFocusRef);

  const shownError = error || catalog.error;
  const incomplete = preset === "custom" && !catalog.ready;

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (submitting || incomplete) {
      return;
    }
    if (preset === "custom") {
      onSubmit(keyPattern, preset, undefined, catalog.chosen);
      return;
    }
    if (preset === "queue-worker") {
      onSubmit(keyPattern, preset, queueKind);
      return;
    }
    onSubmit(keyPattern, preset);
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
        <h2 id={titleId}>Edit permissions</h2>
        <p>
          <span className="visually-hidden">Username </span>
          <span className="bidi-isolate identifier">{displayText(username)}</span>
        </p>
        <form onSubmit={handleSubmit} autoComplete="off">
          <div className="field-stack">
            <label htmlFor="acl-edit-key-prefix">Key prefix</label>
            <input
              id="acl-edit-key-prefix"
              className="identifier-input"
              name="key_pattern"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={keyPattern}
              onChange={(event) => setKeyPattern(event.target.value)}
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
              Save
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
