import type { KeyItem } from "../../api/redisKeys";

/** Where the owner is in the keys: a group, a group without inner groups that is chosen in it, and an open key. */
export type KeysPlace = {
  level: string;
  leaf: string | null;
  openKey: KeyItem | null;
};

export const allKeys: KeysPlace = { level: "", leaf: null, openKey: null };
