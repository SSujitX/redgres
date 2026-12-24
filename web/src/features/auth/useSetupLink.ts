import { useCallback, useLayoutEffect, useState } from "react";

/** A new object for every link that is opened, so that the same one can be tried again. */
export type SetupLink = { token: string };

function linkOf(location: Location): SetupLink | null {
  return location.pathname.replace(/\/+$/, "") === "/setup" ? { token: location.hash.slice(1) } : null;
}

/**
 * The link of the setup page, or null on every other page. Its secret stands behind the # and leaves the
 * address before anything is drawn. After that it is only in the memory of this page. `leave` forgets it
 * and turns the page into the console.
 */
export function useSetupLink(): { link: SetupLink | null; leave: () => void } {
  const [link, setLink] = useState(() => linkOf(window.location));

  useLayoutEffect(() => {
    function clean() {
      if (window.location.hash !== "" && linkOf(window.location)) {
        window.history.replaceState(window.history.state, "", window.location.pathname);
      }
    }
    // Somebody opened another link in the same tab. The browser does not load the page again for that.
    function take() {
      const next = linkOf(window.location);
      if (next?.token) {
        setLink(next);
        clean();
      }
    }
    clean();
    window.addEventListener("hashchange", take);
    return () => window.removeEventListener("hashchange", take);
  }, []);

  const leave = useCallback(() => {
    if (linkOf(window.location)) {
      window.history.replaceState(window.history.state, "", "/");
    }
    setLink(null);
  }, []);
  return { link, leave };
}
