import { useEffect, useState } from "react";
import { copyRefused, copyText } from "../text/copyText";
import CommandText from "./CommandText";
import CopyButton from "./CopyButton";

/** One command for the server, with Copy beside it. For a page that waits until the owner has run it. */
export default function CopyCommand({ text, label }: { text: string; label: string }) {
  const [result, setResult] = useState<"copied" | "failed" | null>(null);
  useEffect(() => {
    if (result !== "copied") {
      return;
    }
    const timer = window.setTimeout(() => setResult(null), 2500);
    return () => window.clearTimeout(timer);
  }, [result]);
  return (
    <div className="copy-command">
      <CommandText className="command-line" text={text} />
      <CopyButton label={label} copied={result === "copied"} onClick={() => void copyText(text).then((ok) => setResult(ok ? "copied" : "failed"))} />
      <span className={result === "failed" ? "copy-refused" : "visually-hidden"} role="status">
        {result === "failed" ? `${copyRefused} Select the text and copy it.` : result === "copied" ? "Copied" : ""}
      </span>
    </div>
  );
}
