import { useEffect, useId, useRef, useState } from "react";
import CopyButton from "../../components/CopyButton";
import { LeaveQuestion, useOneTime } from "../../components/OneTime";
import { copyText } from "../../text/copyText";
import { displayText } from "../../text/displayText";

type KeyTicketProps = {
  name: string;
  secret: string;
  /** The key is in the clipboard, alone or inside a setting. */
  copied: boolean;
  onCopied: () => void;
  onDismiss: () => void;
};

/** A new key, which the server cannot show again. */
export default function KeyTicket({ name, secret, copied, onCopied, onDismiss }: KeyTicketProps) {
  const id = useId();
  const ref = useRef<HTMLElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const [result, setResult] = useState<"copied" | "failed" | null>(null);
  const { question, stay, leave } = useOneTime(true, copied, onDismiss);

  useEffect(() => {
    titleRef.current?.focus({ preventScroll: true });
    ref.current?.scrollIntoView?.({ block: "nearest" });
  }, []);

  async function copy() {
    const ok = await copyText(secret);
    setResult(ok ? "copied" : "failed");
    if (ok) {
      onCopied();
    }
  }

  return (
    <section ref={ref} className="credential-ticket credential-ticket-once key-ticket" role="alertdialog" aria-labelledby={id}>
      <h2 id={id} ref={titleRef} tabIndex={-1}>
        This key is shown once. Copy it now.
      </h2>
      <p className="muted-copy">
        Redgres cannot show it again. If you lose it, delete it and make another. While it stands here, the settings below
        are copied with the key in them.
      </p>
      <dl className="ticket-rows">
        <div>
          <dt>{displayText(name)}</dt>
          <dd className="bidi-isolate identifier">{secret}</dd>
          <CopyButton label="Copy the key" copied={result === "copied"} onClick={() => void copy()} />
        </div>
      </dl>
      <p className={result === "failed" ? "form-error" : "visually-hidden"} role={result === "failed" ? "alert" : "status"}>
        {result === "failed"
          ? "The browser blocked the copy. Select the key above and copy it yourself."
          : result === "copied"
            ? "Key copied."
            : ""}
      </p>
      {question ? (
        <LeaveQuestion id={`${id}-leave`} what="key" titleRef={titleRef} onStay={stay} onLeave={leave} />
      ) : null}
      <div className="ticket-foot" hidden={question !== null}>
        <button type="button" className="primary-button" onClick={onDismiss}>
          I have copied it
        </button>
        <p className="muted-copy">What you copy stays in your computer&rsquo;s clipboard, outside Redgres.</p>
      </div>
    </section>
  );
}
