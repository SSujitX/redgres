import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../../api/client";
import { isLaunchURL, launchExpertTool, type ExpertTool } from "../../api/tools";

export const sessionExpired = "Your session has expired. Sign in again to continue.";
const openFailed = "Could not open the tool.";
const notSetUp = "This tool is not set up.";
const popupBlocked = "Allow pop-ups for this site, then try Open again.";

export function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

/** Opens pgAdmin or Redis Insight in a new tab, through a link that works once and is never shown. */
export function useToolLaunch(csrf: string, onOpened: () => void = () => {}) {
  const [opening, setOpening] = useState<ExpertTool | null>(null);
  const [error, setError] = useState("");
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => () => abortRef.current?.abort(), []);

  async function open(tool: ExpertTool) {
    if (opening) {
      return;
    }
    setError("");
    // With the press itself: the browser blocks a tab that is opened after the answer.
    const popup = window.open("about:blank", "_blank");
    const controller = new AbortController();
    abortRef.current = controller;
    setOpening(tool);
    try {
      const result = await launchExpertTool(tool, csrf, { signal: controller.signal });
      if (controller.signal.aborted) {
        popup?.close();
        return;
      }
      if (result.status === 200 && isLaunchURL(result.body.launch_url)) {
        if (popup && !popup.closed) {
          popup.location.replace(result.body.launch_url);
          onOpened();
        } else {
          setError(popupBlocked);
        }
        return;
      }
      popup?.close();
      if (result.status === 401) {
        setError(sessionExpired);
        return;
      }
      setError(errorMessage(result.body, result.status === 404 ? notSetUp : openFailed));
    } catch (err) {
      popup?.close();
      if (!controller.signal.aborted && !isAbortError(err)) {
        setError(openFailed);
      }
    } finally {
      if (!controller.signal.aborted) {
        setOpening(null);
      }
    }
  }

  return { opening, error, setError, open };
}
