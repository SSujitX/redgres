/**
 * The command that hands the user of a database over to Redgres: the same grant that PostgreSQL gives the console on a
 * user that it makes. The page offers it only after the server has looked at the rights of the user.
 */
export function takeOverCommand(role: string): string {
  const quoted = `'${role.replaceAll("'", "'\\''")}'`;
  return `runuser -u postgres -- psql -X -v role=${quoted} <<<'GRANT :"role" TO redgres_admin WITH ADMIN TRUE, INHERIT TRUE, SET TRUE'`;
}
