/** The id of a heading in the page, so that the list of headings and Search can jump to it. */
export function headingPlace(heading: string): string {
  return `doc-${heading
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "")}`;
}

/** The id of a command on the page of all commands. */
export function commandPlace(id: string): string {
  return `command-${id}`;
}
