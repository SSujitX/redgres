export const minimumLength = 15;
const maximumBytes = 1024;

/** What the server counts: characters, not the units of UTF-16. */
export function lengthOf(password: string): number {
  return Array.from(password).length;
}

const plain = (text: string) => text.trim().toLowerCase();

/** What a new password still lacks, by the rules of the server, or that it is fine. */
export function judgePassword(password: string, username: string): { fine: boolean; text: string } {
  const missing = minimumLength - lengthOf(password);
  if (password === "" || missing === minimumLength) {
    return { fine: false, text: `At least ${minimumLength} characters.` };
  }
  if (missing > 0) {
    return { fine: false, text: `${missing} more ${missing === 1 ? "character" : "characters"}.` };
  }
  if (plain(password) === "") {
    return { fine: false, text: "Use more than spaces." };
  }
  if (plain(password) === plain(username)) {
    return { fine: false, text: "Use something other than your username." };
  }
  if (new TextEncoder().encode(password).length > maximumBytes) {
    return { fine: false, text: "This password is too long." };
  }
  return { fine: true, text: "Long enough." };
}
