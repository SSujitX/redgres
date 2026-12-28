import { useEffect, useRef } from "react";
import type { UrlReach } from "../../api/postgresAccess";
import ConnectionRow from "../../components/ConnectionRow";
import CopyCommand from "../../components/CopyCommand";
import Icon from "../../components/icons";
import UrlReachNote from "../../components/UrlReachNote";
import { composeLines, joinCommand, ownNetworkCommand } from "./containers";

export type Connection = {
  username: string;
  /** Whether Redgres has the password: present, missing or not_available. */
  saved: string;
  /** There is no vault at all, so it can never have one. */
  noVault: boolean;
  maskedUrl: string;
  /** The same for containers. Empty where Redis is in no network for them. */
  maskedContainersUrl: string;
  reach: UrlReach | undefined;
  /** It said present, and then Redis refused the password. */
  lost?: boolean;
};

/** Which of the two URLs somebody copies. */
export type CopiedUrl = "programs" | "containers";

/** Alone it is only the URL. */
function onlyRow(enabled: boolean) {
  return {
    label: "URL",
    about: enabled ? "Signs in as this user" : "This user is disabled. Redis refuses this URL until you enable it.",
  };
}

/** With a second URL for containers each says who it is for. */
function twoRows(enabled: boolean) {
  const refused = "Refused until you enable this user";
  return {
    programs: {
      label: "Programs on this server",
      copyName: "Copy URL for programs",
      about: enabled ? "Everything outside Docker" : refused,
    },
    containers: {
      label: "Containers on this server",
      copyName: "Copy URL for containers",
      about: enabled ? "On a network with Redis" : refused,
    },
  };
}

/** The longer names have a line of their own where the two stand side by side. */
function connectClass(two: boolean) {
  return two ? "db-connect db-connect-named" : "db-connect";
}

/** What makes the second URL work. Closed, because it is done once for each application. */
function JoinContainers({ username, onMore }: { username: string; onMore: () => void }) {
  return (
    <details className="open-more join-containers">
      <summary>
        <Icon name="chevron-right" size={16} />
        Connect a container
      </summary>
      <div>
        <div>
          <p>Run this once on the server, as root. It makes a network that only this application and Redis are on.</p>
          <CopyCommand text={ownNetworkCommand(username)} label="Copy the commands for the network" />
        </div>
        <div>
          <p>In the Compose file, add these lines and write the name of your service for app. Then start it again.</p>
          <CopyCommand text={composeLines(username)} label="Copy the lines for Compose" />
        </div>
        <div>
          <p>Or join a container that runs already. Do it again when that container is made anew.</p>
          <CopyCommand text={joinCommand(username)} label="Copy the command" />
        </div>
        <p>
          <button type="button" className="doc-link" onClick={onMore}>
            More about containers
          </button>
        </p>
      </div>
    </details>
  );
}

/** Has the text that comes, unseen, so nothing below it moves when it is there. */
export function ConnectSkeleton({ username, enabled, containers }: { username: string; enabled: boolean; containers: boolean }) {
  const copy = { disabled: true, busy: false, copied: false, onCopy: () => {} };
  return (
    <>
      <p className="visually-hidden" role="status">
        Loading connection.
      </p>
      <div className={`${connectClass(containers)} db-connect-loading`} aria-hidden="true">
        <dl>
          <ConnectionRow {...(containers ? twoRows(enabled).programs : onlyRow(enabled))} url={`redis://${username}:********@127.0.0.1:6380/0`} copy={copy} />
          {containers ? (
            <ConnectionRow {...twoRows(enabled).containers} url={`redis://${username}:********@redgres-redis:6379/0`} copy={copy} />
          ) : null}
        </dl>
        <p className="muted-copy">{containers ? "A copied URL contains the real password." : "The copied URL contains the real password."}</p>
        {enabled ? <UrlReachNote engine="redis" count={1} containers={containers} reach="server" onElsewhere={() => {}} /> : null}
        {containers ? <JoinContainers username={username} onMore={() => {}} /> : null}
      </div>
    </>
  );
}

type HowToConnectProps = {
  connection: Connection;
  /** Redis lets the user in. */
  enabled: boolean;
  disabled: boolean;
  busy: boolean;
  copied: CopiedUrl | null;
  onCopy: (which: CopiedUrl, button: HTMLButtonElement) => void;
  onRetry: () => void;
  /** Left out while a new password cannot be made. */
  onRotate?: (button: HTMLButtonElement) => void;
  onElsewhere: () => void;
  onContainers: () => void;
};

export default function HowToConnect({
  connection,
  enabled,
  disabled,
  busy,
  copied,
  onCopy,
  onRetry,
  onRotate,
  onElsewhere,
  onContainers,
}: HowToConnectProps) {
  const present = connection.saved === "present";
  const missing = connection.saved === "missing";
  const lost = connection.lost === true;
  const two = connection.maskedContainersUrl !== "";
  const rotateRef = useRef<HTMLButtonElement | null>(null);

  // The button that was pressed went away with the password that does not work.
  useEffect(() => {
    if (lost && document.activeElement === document.body) {
      rotateRef.current?.focus();
    }
  }, [lost]);

  const copyOf = (which: CopiedUrl) =>
    present
      ? { disabled, busy, copied: copied === which, onCopy: (button: HTMLButtonElement) => onCopy(which, button) }
      : undefined;

  return (
    <div className={connectClass(two)}>
      <dl>
        <ConnectionRow
          {...(two ? twoRows(enabled).programs : onlyRow(enabled))}
          url={connection.maskedUrl}
          copy={copyOf("programs")}
        />
        {two ? (
          <ConnectionRow
            {...twoRows(enabled).containers}
            url={connection.maskedContainersUrl}
            copy={copyOf("containers")}
          />
        ) : null}
      </dl>
      {present ? (
        <p className="muted-copy">{two ? "A copied URL contains the real password." : "The copied URL contains the real password."}</p>
      ) : missing || connection.noVault ? (
        <p className="db-connect-why" role={lost ? "alert" : undefined}>
          {missing
            ? "Redgres has no password for this user that works, so it cannot copy the whole URL."
            : "Redgres has no vault here to save passwords in, so it cannot copy the whole URL."}{" "}
          <button
            ref={rotateRef}
            type="button"
            className="doc-link"
            disabled={!onRotate}
            onClick={(event) => onRotate?.(event.currentTarget)}
          >
            Rotate
          </button>{" "}
          makes a new password and {missing ? "saves it" : "shows it once"}. The old one stops working then.
        </p>
      ) : (
        <p className="db-connect-why">
          Redgres keeps passwords in its vault in PostgreSQL and cannot reach it now, so it cannot copy the whole URL.{" "}
          <button type="button" className="doc-link" onClick={onRetry}>
            Try again
          </button>
        </p>
      )}
      {present && enabled ? (
        <UrlReachNote engine="redis" count={1} containers={two} reach={connection.reach} onElsewhere={onElsewhere} />
      ) : null}
      {two ? <JoinContainers username={connection.username} onMore={onContainers} /> : null}
      {copied ? (
        <p className="visually-hidden" role="status">
          URL copied.
        </p>
      ) : null}
    </div>
  );
}
