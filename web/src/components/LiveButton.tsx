const liveWords = { on: "Live", off: "Paused", retrying: "Trying again" };

/** Says whether the page renews itself, and stops or starts that. */
export default function LiveButton({
  live,
  disabled,
  onFollow,
}: {
  live: keyof typeof liveWords;
  disabled: boolean;
  onFollow: (on: boolean) => void;
}) {
  const action = live === "off" ? "Go on showing new numbers" : "Stop showing new numbers";
  return (
    <button
      type="button"
      className={`text-button log-live log-live-${live}`}
      aria-label={`${liveWords[live]}. ${action}`}
      title={action}
      disabled={disabled}
      onClick={() => onFollow(live === "off")}
    >
      {liveWords[live]}
    </button>
  );
}
