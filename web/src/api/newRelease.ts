/**
 * The version of Redgres that is out and not installed, or empty when there is none or nobody knows.
 * Whoever reads the state of the server tells it here, so the menu need not ask for it again.
 */
let version = "";
const listeners = new Set<() => void>();

export function newRelease(): string {
  return version;
}

export function tellNewRelease(next: string) {
  if (next !== version) {
    version = next;
    listeners.forEach((listener) => listener());
  }
}

export function subscribeNewRelease(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
