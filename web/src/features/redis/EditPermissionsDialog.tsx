import { useId, useState, type RefObject } from "react";
import type { RedisAclPreset, RedisAclQueueKind } from "../../api/redis";
import Dialog from "../../components/Dialog";
import NameField from "../../components/NameField";
import { displayText } from "../../text/displayText";
import { commandText } from "./commandText";
import { CommandList, KeyPrefixHint, PermissionFields, presetLabel, useCommandCatalog } from "./permissions";

export type PermissionChange = {
  keyPattern: string;
  preset: RedisAclPreset;
  queueKind?: RedisAclQueueKind;
  commands?: string[];
  dropRules: string[];
};

type EditPermissionsDialogProps = {
  username: string;
  keyPattern: string;
  preset: RedisAclPreset;
  queueKind: RedisAclQueueKind;
  inspectCommands: string[];
  /** Rules that somebody added outside of Redgres. Saving takes them away, so they are named and agreed to. */
  byHand: string[];
  /** The command that Redis refused, when the owner comes from there. The preset and the ticks have it already. */
  allow?: string;
  error: string;
  submitting: boolean;
  returnFocusRef?: RefObject<HTMLElement | null>;
  onCancel: () => void;
  onSubmit: (change: PermissionChange) => void;
};

export default function EditPermissionsDialog({
  username,
  keyPattern: initialKeyPattern,
  preset: initialPreset,
  queueKind: initialQueueKind,
  inspectCommands,
  byHand,
  allow,
  error,
  submitting,
  returnFocusRef,
  onCancel,
  onSubmit,
}: EditPermissionsDialogProps) {
  const [keyPattern, setKeyPattern] = useState(initialKeyPattern);
  const [preset, setPreset] = useState<RedisAclPreset>(initialPreset);
  const [queueKind, setQueueKind] = useState<RedisAclQueueKind>(initialQueueKind);
  /** What was agreed to. Somebody can add a rule while the dialog is open, and then it is asked again. */
  const [agreed, setAgreed] = useState("");
  const catalog = useCommandCatalog(preset === "custom", inspectCommands);
  const errorId = useId();
  const prefixHintId = useId();
  const rules = byHand.join(" ");

  function handleConfirm() {
    onSubmit({
      keyPattern,
      preset,
      queueKind: preset === "queue-worker" ? queueKind : undefined,
      commands: preset === "custom" ? catalog.chosen : undefined,
      dropRules: byHand,
    });
  }

  return (
    <Dialog
      title="Edit permissions"
      intro={
        <>
          <span className="visually-hidden">Username </span>
          <span className="bidi-isolate identifier">{displayText(username)}</span> keeps its password.
        </>
      }
      confirmLabel="Save"
      incomplete={(preset === "custom" && !catalog.ready) || agreed !== rules}
      submitting={submitting}
      error={error}
      errorId={errorId}
      loading={catalog.loading}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={handleConfirm}
    >
      {allow ? (
        <p>
          <span className="bidi-isolate identifier">{commandText(allow)}</span>{" "}
          {initialPreset === "app" ? `comes with “${presetLabel("app")}”` : "is ticked below"}. Save to allow it.
        </p>
      ) : null}
      {byHand.length > 0 ? (
        <div className="by-hand">
          <p>Somebody added these rules outside Redgres. Saving takes them away:</p>
          <CommandList values={byHand} />
          <label className="care-agree">
            <input
              type="checkbox"
              checked={agreed === rules}
              aria-disabled={submitting || undefined}
              onChange={(event) => submitting || setAgreed(event.target.checked ? rules : "")}
            />
            Take these rules away
          </label>
        </div>
      ) : null}
      <div className="field-stack">
        <NameField
          label="Key prefix"
          name="key_pattern"
          value={keyPattern}
          onChange={setKeyPattern}
          invalid={error !== ""}
          describedBy={error ? `${prefixHintId} ${errorId}` : prefixHintId}
          required
          readOnly={submitting}
        />
        <KeyPrefixHint id={prefixHintId} input={keyPattern} />
      </div>
      <PermissionFields
        preset={preset}
        queueKind={queueKind}
        catalog={catalog}
        wanted={allow ? [allow] : undefined}
        submitting={submitting}
        onPresetChange={setPreset}
        onQueueKindChange={setQueueKind}
      />
    </Dialog>
  );
}
