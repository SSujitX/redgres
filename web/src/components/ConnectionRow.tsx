import CopyButton from "./CopyButton";
import UrlText from "./UrlText";

type ConnectionRowProps = {
  label: string;
  /** What this URL is for. */
  about: string;
  /** With stars in the place of the password. */
  url: string;
  /** Left out where there is no password to copy. */
  copy?: {
    disabled: boolean;
    busy: boolean;
    copied: boolean;
    onCopy: (button: HTMLButtonElement) => void;
  };
};

/** One way to connect: its URL without the password, and a button that copies the real one. */
export default function ConnectionRow({ label, about, url, copy }: ConnectionRowProps) {
  return (
    <div className="db-connect-row">
      <dt>{label}</dt>
      <dd className="bidi-isolate identifier masked-connection-url">
        <UrlText value={url} />
      </dd>
      <dd className="db-connect-about muted-copy">{about}</dd>
      {copy ? (
        <dd className="db-connect-copy">
          <CopyButton
            label={`Copy ${label}`}
            copied={copy.copied}
            disabled={copy.disabled}
            aria-disabled={copy.busy || undefined}
            onClick={(event) => copy.onCopy(event.currentTarget)}
          />
        </dd>
      ) : null}
    </div>
  );
}
