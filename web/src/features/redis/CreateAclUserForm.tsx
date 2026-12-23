import { useId, useRef, useState, type RefObject } from "react";
import type { RedisAclPreset, RedisAclQueueKind } from "../../api/redis";
import Dialog from "../../components/Dialog";
import NameField from "../../components/NameField";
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

const minUsernameLength = 3;
const maxUsernameLength = 48;

const usernameRule = "Use lowercase letters, numbers, hyphens and underscores. Start with a letter or number.";

/** Why Redgres refuses a username like this. Too short is only wrong once it is sent. */
function usernameProblem(username: string, sent: boolean): string {
  if (username !== "" && !/^[a-z0-9][a-z0-9_-]*$/.test(username)) {
    return usernameRule;
  }
  if (username.length > maxUsernameLength || (sent && username.length < minUsernameLength)) {
    return `Use ${minUsernameLength} to ${maxUsernameLength} characters.`;
  }
  return "";
}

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
  const [sent, setSent] = useState(false);
  const usernameRef = useRef<HTMLInputElement | null>(null);
  const errorId = useId();
  const prefixHintId = useId();

  function handleUsername(value: string) {
    setUsername(value);
    if (!prefixEdited.current) {
      setKeyPattern(suggestedKeyPattern(value));
    }
  }

  function handleConfirm() {
    if (usernameProblem(username, true) !== "") {
      setSent(true);
      usernameRef.current?.focus();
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
    <Dialog
      title="Create ACL user"
      confirmLabel="Create"
      incomplete={username === "" || keyPattern === "" || (preset === "custom" && !catalog.ready)}
      submitting={submitting}
      error={error || catalog.error}
      errorId={errorId}
      loading={catalog.loading}
      returnFocusRef={returnFocusRef}
      onCancel={onCancel}
      onConfirm={handleConfirm}
    >
      <div className="field-stack">
        <NameField
          label="Username"
          name="username"
          hint={usernameRule}
          value={username}
          onChange={handleUsername}
          problem={usernameProblem(username, sent)}
          invalid={error !== ""}
          describedBy={error ? errorId : undefined}
          inputRef={usernameRef}
          required
          readOnly={submitting}
        />
        <NameField
          label="Key prefix"
          name="key_pattern"
          value={keyPattern}
          onChange={(value) => {
            prefixEdited.current = true;
            setKeyPattern(value);
          }}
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
    </Dialog>
  );
}
