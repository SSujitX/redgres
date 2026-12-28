import { useState, type RefObject } from "react";
import { removeWay, setAlerts, setLife, type Alerts, type AlertsAnswer, type AlertWay } from "../../api/alerts";
import { isPrivateConnection } from "../../connection";
import type { SectionId } from "../../nav";
import BackupDialog from "../backups/BackupDialog";
import { NotEncrypted } from "../backups/BackupParts";
import { wayName } from "./alertText";
import Field from "./Field";
import OwnNetwork from "./OwnNetwork";
import { useFields } from "./useFields";

type SmallDialogProps = {
  csrf: string;
  returnFocusRef: RefObject<HTMLElement | null>;
  onDone: (answer: AlertsAnswer) => void;
  onOutdated: () => void;
  onCancel: () => void;
};

export function RemoveWayDialog({ way, last, csrf, ...rest }: SmallDialogProps & { way: AlertWay; last: boolean }) {
  return (
    <BackupDialog<AlertsAnswer>
      {...rest}
      title="Remove this way?"
      intro={
        <>
          <span className="bidi-isolate">{wayName(way)}</span> gets one last message that says so, and then no more.{" "}
          {last ? "It is the only one, so nobody is told when something goes wrong." : ""}
        </>
      }
      confirm="Remove"
      passwordFirst
      send={(password) => removeWay(way.id, password, csrf)}
    />
  );
}

type LifeDialogProps = SmallDialogProps & { life: Alerts["life"]; onNavigate: (id: SectionId) => void };

/** The address of a watch service, which is called every five minutes. */
export function LifeDialog({ life, csrf, onNavigate, ...rest }: LifeDialogProps) {
  const encrypted = isPrivateConnection();
  const form = useFields("life");
  const [ownNetwork, setOwnNetwork] = useState(life?.own_network ?? false);
  const address = form.entered.address ?? "";
  const asksNetwork = /^http:\/\//i.test(address);
  return (
    <BackupDialog<AlertsAnswer>
      {...rest}
      title={life ? "Change the watch service" : "Set up a watch service"}
      intro="It writes to you when Redgres stops calling, so it must not run on this server."
      confirm="Save and call once"
      incomplete={address === ""}
      refusal={encrypted ? undefined : <NotEncrypted go={{ onNavigate }} />}
      send={(password) => setLife(address, asksNetwork && ownNetwork, password, csrf)}
      onFields={form.show}
    >
      {(submitting) =>
        encrypted ? (
          <div ref={form.ref} className="way-form">
            <ol className="way-steps">
              <li>
                At{" "}
                <a href="https://healthchecks.io" target="_blank" rel="noreferrer">
                  healthchecks.io
                </a>{" "}
                or{" "}
                <a href="https://betterstack.com/uptime" target="_blank" rel="noreferrer">
                  Better Stack
                </a>
                , make a free account. Uptime Kuma on another server of yours works as well.
              </li>
              <li>Make a check there that expects a call every 5 minutes, and gives it 15 minutes more.</li>
              <li>Copy the address that it shows, and enter it here.</li>
            </ol>
            <Field
              {...form.field("address", submitting)}
              data-autofocus
              inputMode="url"
              label="Address to call"
              hint={life ? `Now it is ${life.address}.` : undefined}
            />
            {asksNetwork ? <OwnNetwork checked={ownNetwork} submitting={submitting} onChange={setOwnNetwork} /> : null}
          </div>
        ) : null
      }
    </BackupDialog>
  );
}

export function LifeOffDialog({ csrf, ...rest }: SmallDialogProps) {
  return (
    <BackupDialog<AlertsAnswer>
      {...rest}
      title="Turn off the watch service?"
      intro="Redgres no longer calls it. Pause or delete the check there too, or it reports this server as down."
      confirm="Turn off"
      passwordFirst
      send={(password) => setLife("", false, password, csrf)}
    />
  );
}

export function NameDialog({ alerts, csrf, ...rest }: SmallDialogProps & { alerts: Alerts }) {
  const form = useFields("life");
  const name = form.entered.server_name ?? alerts.server_name;
  return (
    <BackupDialog<AlertsAnswer>
      {...rest}
      title="Name of this server"
      confirm="Save"
      incomplete={name.trim() === alerts.server_name}
      send={(password) => setAlerts(name, alerts.sign_ins, password, csrf)}
      onFields={form.show}
    >
      {(submitting) => (
        <div ref={form.ref} className="way-form">
          <Field
            {...form.field("server_name", submitting)}
            value={name}
            data-autofocus
            label="Name"
            hint={`Every message begins with it. Without one it is ${alerts.server_name_default}.`}
          />
        </div>
      )}
    </BackupDialog>
  );
}

export function SignInsDialog({ alerts, csrf, ...rest }: SmallDialogProps & { alerts: Alerts }) {
  const on = !alerts.sign_ins;
  return (
    <BackupDialog<AlertsAnswer>
      {...rest}
      title={on ? "Say when somebody signs in from a new address?" : "Say nothing about new addresses?"}
      intro={
        on
          ? "You then get a message when the console is opened from an address that is not in the audit log of the last 90 days."
          : `Then nobody tells you when somebody else signs in with your password. Audit still shows every sign-in.${alerts.ways.length > 0 ? " One last message says that this was turned off." : ""}`
      }
      confirm={on ? "Turn on" : "Turn off"}
      passwordFirst
      send={(password) => setAlerts(alerts.server_name, on, password, csrf)}
    />
  );
}
