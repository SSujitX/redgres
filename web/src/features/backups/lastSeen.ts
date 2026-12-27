import type { Moved } from "../../api/backups";

/**
 * What the backups had to say on Overview at the last visit. The next one begins with it, so that nothing moves down
 * under a finger when the answer comes. It is kept in memory only and goes with the session.
 */
export const lastSeen = {
  moved: null as Moved | null,
  problem: "",
  outside: [] as string[],
  forget() {
    this.moved = null;
    this.problem = "";
    this.outside = [];
  },
};
