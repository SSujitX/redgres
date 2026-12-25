/** Makes the link that opens the page where the account is created. It works once, for 30 minutes. */
export const makeSetupLink = "sudo /opt/redgres/current/redgres setup-link";

/** Asks for the password of the file that the first page sent, and brings everything in it back. */
export const restoreEverything = "sudo /opt/redgres/current/redgres restore";
