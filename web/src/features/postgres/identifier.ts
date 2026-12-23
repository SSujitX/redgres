const identifierPattern = /^[A-Za-z_][A-Za-z0-9_]*$/;
const maxIdentifierLength = 63;
export const identifierRule = "Use letters, numbers and underscores. Start with a letter or underscore.";

/** Why PostgreSQL project names like this are refused, or "" when nothing is wrong yet. */
export function identifierProblem(name: string): string {
  if (name === "") {
    return "";
  }
  if (!identifierPattern.test(name)) {
    return identifierRule;
  }
  return name.length > maxIdentifierLength ? `Use ${maxIdentifierLength} characters or fewer.` : "";
}

export function isValidIdentifier(name: string): boolean {
  return name !== "" && identifierProblem(name) === "";
}

export function suggestedOwner(database: string): string {
  return identifierPattern.test(database) ? `app_${database}` : "";
}
