/** Stands where settings would be. Why, and what to do about it, is said once at the top of the page. */
export default function Missing({ children }: { children: string }) {
  return <p className="setting-missing muted-copy">{children}</p>;
}
