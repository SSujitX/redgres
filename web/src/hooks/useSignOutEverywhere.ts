import { useCallback, useEffect, useRef } from "react";

/**
 * Tells the other tabs of this browser that the owner signed out, and hears it from them. A password or a key could
 * otherwise stay on a tab that sends no request. Returns what to call after signing out.
 */
export function useSignOutEverywhere(onSignedOut: () => void): () => void {
  const channel = useRef<BroadcastChannel | null>(null);

  useEffect(() => {
    if (typeof BroadcastChannel !== "function") {
      return;
    }
    const opened = new BroadcastChannel("redgres-sign-out");
    opened.onmessage = onSignedOut;
    channel.current = opened;
    return () => {
      channel.current = null;
      opened.close();
    };
  }, [onSignedOut]);

  return useCallback(() => channel.current?.postMessage(null), []);
}
