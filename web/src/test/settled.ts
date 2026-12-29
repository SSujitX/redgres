import { waitFor } from "@testing-library/react";

/** For a test that has seen what it wanted while the page still loads: waits for the rest, so that React does not complain. */
export const settled = () => waitFor(() => undefined);
