import { useEffect, useRef, useState } from "react";
import { errorMessage, type ApiResult } from "../../api/client";
import { fetchChangeSwitches, setChangeSwitch, type ChangeKind, type ChangeSwitch } from "../../api/settings";
import Dialog from "../../components/Dialog";
import { wrongOwnerPassword } from "../../components/DestructiveDialog";
import PasswordField from "../../components/PasswordField";

type Permission = {
  /** What it is called in Settings, and what that means. */
  label: string;
  about: string;
  title: string;
  intro: string;
};

export const permissions: Record<ChangeKind, Permission> = {
  postgres_row_edit: {
    label: "Change rows",
    about: "Add rows and change values in project databases.",
    title: "Allow changing rows?",
    intro: "You can then add and change rows in every project database. Redgres still shows each change before it is saved.",
  },
  postgres_row_delete: {
    label: "Delete rows",
    about: "Delete the rows you select in a table.",
    title: "Allow deleting rows?",
    intro: "You can then delete rows in every project database. Each time you still type the table name and your password.",
  },
  postgres_truncate: {
    label: "Empty tables",
    about: "Remove every row of a table or of a whole database.",
    title: "Allow emptying tables?",
    intro: "You can then remove all rows of a table or of a whole project database. Each time you still type its name and your password.",
  },
  postgres_drop: {
    label: "Delete databases",
    about: "Only with a tested backup of which there is a copy outside this server.",
    title: "Allow deleting databases?",
    intro: "You can then delete a project database. Each time Redgres still asks for a tested backup and a copy of it outside this server. A download counts, and so does a copy that Redgres sent.",
  },
  redis_key_edit: {
    label: "Change Redis values",
    about: "Change values, fields and expiry times.",
    title: "Allow changing Redis values?",
    intro: "You can then change values and expiry times. Redgres still shows each change before it is saved.",
  },
  redis_key_delete: {
    label: "Delete Redis keys",
    about: "Delete the keys you select.",
    title: "Allow deleting Redis keys?",
    intro: "You can then delete keys. Redgres still lists them first and asks for your password.",
  },
};

const notSaved = "This setting could not be saved.";

/** `unknown` while loading or without an answer: then the server's refusal decides. */
export type PermissionState = "on" | "off" | "server-off" | "unknown";

/**
 * What the console may change. Asking for something that is turned off offers to
 * turn it on, and then carries on with what was asked.
 */
export function useChangeSwitches(csrf: string) {
  const [switches, setSwitches] = useState<ChangeSwitch[] | null>(null);
  /** What came instead of the switches. Nobody answered when it holds null. */
  const [failure, setFailure] = useState<{ result: ApiResult<unknown> | null } | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [asking, setAsking] = useState<{ kind: ChangeKind; proceed: () => void } | null>(null);
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const openerRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    fetchChangeSwitches({ signal: controller.signal }).then(
      (result) => {
        if (controller.signal.aborted) {
          return;
        }
        if (result.status === 200 && Array.isArray(result.body.switches)) {
          setSwitches(result.body.switches);
        } else {
          setFailure({ result });
        }
      },
      () => setFailure(controller.signal.aborted ? null : { result: null }),
    );
    return () => controller.abort();
  }, [attempt]);

  function retry() {
    setFailure(null);
    setAttempt((count) => count + 1);
  }

  function state(kind: ChangeKind): PermissionState {
    const found = switches?.find((item) => item.name === kind);
    if (!found) {
      return "unknown";
    }
    if (found.allowed) {
      return "on";
    }
    return found.set_by === "server" ? "server-off" : "off";
  }

  function close() {
    setAsking(null);
    setPassword("");
    setError("");
    setSubmitting(false);
  }

  /** Runs `proceed` now, or after the owner allowed this kind of change. */
  function withPermission(kind: ChangeKind, opener: HTMLElement | null, proceed: () => void) {
    if (state(kind) === "off") {
      openerRef.current = opener;
      setAsking({ kind, proceed });
      return;
    }
    proceed();
  }

  function keep(changed: ChangeSwitch) {
    setSwitches((current) => (current ?? []).map((item) => (item.name === changed.name ? changed : item)));
  }

  /** Taking a permission away needs no password. Answers with a reason when it did not work. */
  async function turnOff(kind: ChangeKind): Promise<string> {
    try {
      const result = await setChangeSwitch(kind, false, "", csrf);
      if (result.status === 200 && result.body.switch) {
        keep(result.body.switch);
        return "";
      }
      return errorMessage(result.body, notSaved);
    } catch {
      return notSaved;
    }
  }

  async function allow() {
    if (!asking) {
      return;
    }
    setSubmitting(true);
    setError("");
    const { kind, proceed } = asking;
    try {
      const result = await setChangeSwitch(kind, true, password, csrf);
      if (result.status === 200 && result.body.switch) {
        keep(result.body.switch);
        close();
        proceed();
        return;
      }
      setPassword("");
      setError(
        result.body.error?.code === "reauth_required"
          ? wrongOwnerPassword
          : errorMessage(result.body, notSaved),
      );
    } catch {
      setError(notSaved);
    }
    setSubmitting(false);
  }

  const dialog = asking ? (
    <Dialog
      title={permissions[asking.kind].title}
      intro={`${permissions[asking.kind].intro} You can turn this off again in Settings.`}
      confirmLabel="Allow"
      incomplete={password === ""}
      submitting={submitting}
      error={error}
      returnFocusRef={openerRef}
      onCancel={close}
      onConfirm={() => void allow()}
    >
      <PasswordField value={password} submitting={submitting} onChange={setPassword} />
    </Dialog>
  ) : null;

  return { switches, failure, retry, state, withPermission, turnOff, dialog };
}

export type ChangePermissions = ReturnType<typeof useChangeSwitches>;
