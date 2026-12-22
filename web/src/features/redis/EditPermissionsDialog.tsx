import { useId, useState, type RefObject } from "react";
import type { RedisAclPreset, RedisAclQueueKind } from "../../api/redis";
import Dialog, { DialogError } from "../../components/Dialog";
import NameField from "../../components/NameField";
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
  const errorId = useId();
  const prefixHintId = useId();

  function handleConfirm() {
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
    <Dialog
      title="Edit permissions"
      intro={
        <>
          <span className="visually-hidden">Username </span>
          <span className="bidi-isolate identifier">{displayText(username)}</span>
        </>
      }
      confirmLabel="Save"
      incomplete={preset === "custom" && !catalog.ready}
      submitting={submitting}
      loading={catalog.loading}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={handleConfirm}
    >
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
        submitting={submitting}
        onPresetChange={setPreset}
        onQueueKindChange={setQueueKind}
      />
      <DialogError id={errorId}>{error || catalog.error}</DialogError>
    </Dialog>
  );
}
