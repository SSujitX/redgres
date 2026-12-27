import type { UrlReach } from "../api/postgresAccess";

type UrlReachNoteProps = {
  engine: "postgres" | "redis";
  /** How many URLs stand above it. */
  count: number;
  reach: UrlReach | undefined;
  /** One of them is for containers. */
  containers?: boolean;
  /** Goes to where other computers can be let in. */
  onElsewhere: () => void;
};

/** Says that connection URLs work on this server only. Where they work everywhere there is nothing to say. */
export default function UrlReachNote({ engine, count, containers = false, reach, onElsewhere }: UrlReachNoteProps) {
  if (reach !== "server" || count === 0) {
    return null;
  }
  return (
    <p className="url-reach">
      {containers
        ? "These URLs work on this server only. To use the one for programs elsewhere, "
        : count > 1
          ? "These URLs work for programs on this server only. To use them elsewhere, "
          : "This URL works for programs on this server only. To use it elsewhere, "}
      <button type="button" className="doc-link" onClick={onElsewhere}>
        {engine === "postgres" ? "open access" : "use an SSH tunnel"}
      </button>
      .
    </p>
  );
}
