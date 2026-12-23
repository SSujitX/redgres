/**
 * How many lines an index had when it was last shown, so that nothing moves when
 * it is shown again. The names of key groups can hold secrets: the shell forgets
 * them when it closes.
 */
export const indexLengths = new Map<string, number>();
