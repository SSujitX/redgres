import { useEffect, useState } from "react";
import { copyText } from "../text/copyText";
import CopyButton from "./CopyButton";

/** One command for the server, with Copy beside it. For a page that waits until the owner has run it. */
export default function CopyCommand({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) {
      return;
    }
    const timer = window.setTimeout(() => setCopied(false), 2500);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return (
    <div className="copy-command">
      <code className="command-line">{text}</code>
      <CopyButton label={label} copied={copied} onClick={() => void copyText(text).then(setCopied)} />
      <span className="visually-hidden" role="status">
        {copied ? "Copied" : ""}
      </span>
    </div>
  );
}
