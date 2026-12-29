import { createContext, useContext, type ReactNode } from "react";
import { useServerSystem, type ServerSystem } from "../../serverSystem";
import { lookupDoc, type DocArticleId } from "./catalog";
import CommandLine, { CopyBlock } from "./CommandLine";
import { lookupCommand } from "./commands";
import { headingPlace } from "./places";

/** What an article needs from the page around it. */
export type DocsContextValue = {
  article: DocArticleId | null;
  /** Opens an article, at a heading or command when a place is given. */
  open: (id: DocArticleId, place?: string) => void;
  /** Goes to a place in the article that is open. */
  jump: (place: string) => void;
  onTry?: (text: string) => void;
};

export const DocsContext = createContext<DocsContextValue>({ article: null, open: () => {}, jump: () => {} });

/** From this number of headings an article lists them. */
const listHeadingsFrom = 4;

/** The first paragraph, which says what the article is about, and the list of its headings. */
export function Lead({ children }: { children: ReactNode }) {
  return (
    <>
      <p className="doc-lead">{children}</p>
      <Headings />
    </>
  );
}

export function Headings() {
  const { article, jump } = useContext(DocsContext);
  const headings = (article && lookupDoc(article)?.headings) || [];
  if (headings.length < listHeadingsFrom) {
    return null;
  }
  return (
    <nav className="doc-toc" aria-label="In this article">
      <div>
        <p className="doc-toc-title">In this article</p>
        <ul>
          {headings.map((heading) => (
            <li key={heading}>
              <button type="button" onClick={() => jump(headingPlace(heading))}>
                {heading}
              </button>
            </li>
          ))}
        </ul>
      </div>
    </nav>
  );
}

/** A heading the list of headings and Search can jump to. The catalog names it too. */
export function H2({ children }: { children: string }) {
  return (
    <h2 id={headingPlace(children)} tabIndex={-1}>
      {children}
    </h2>
  );
}

/** One command of commands.ts. */
export function Cmd({ id }: { id: string }) {
  const { onTry } = useContext(DocsContext);
  const command = lookupCommand(id, useServerSystem());
  if (!command) {
    throw new Error(`Unknown command in an article: ${id}`);
  }
  return <CommandLine command={command} onTry={onTry} />;
}

/** A sentence that is true on one kind of system only. */
export function On({ system, children }: { system: ServerSystem; children: ReactNode }) {
  return useServerSystem() === system ? <>{children}</> : null;
}

/** Where PostgreSQL keeps its databases. */
export function DatabaseFiles() {
  return <code>{useServerSystem() === "rhel" ? "/var/lib/pgsql" : "/var/lib/postgresql"}</code>;
}

/** Text to copy that is not for the shell of the server: another computer, or program code. */
export function Example({ title, children }: { title: string; children: string }) {
  return (
    <div className="doc-command">
      <p className="doc-command-title">{title}</p>
      <CopyBlock text={children} name={title} />
    </div>
  );
}

/** A link to another article. */
export function DocLink({ to, at, children }: { to: DocArticleId; at?: string; children?: string }) {
  const { open } = useContext(DocsContext);
  return (
    <button type="button" className="doc-link" data-to={to} data-at={at} onClick={() => open(to, at ? headingPlace(at) : undefined)}>
      {children ?? lookupDoc(to)?.title}
    </button>
  );
}

/** Stands wherever a program is sent to the pooled port, because some lose rows there. */
export function PooledNeeds() {
  return (
    <>
      PHP, Laravel, and Go with lib/pq, such as Gitea, need{" "}
      <DocLink to="postgres-connect" at="PHP, Laravel and Go with lib/pq">
        one more setting there
      </DocLink>
      .
    </>
  );
}

/** A name exactly as the console shows it. */
export function Ui({ children }: { children: ReactNode }) {
  return <b>{children}</b>;
}

export function Terms({ children }: { children: ReactNode }) {
  return <dl className="doc-terms">{children}</dl>;
}

export function Term({ name, children }: { name: ReactNode; children: ReactNode }) {
  return (
    <div>
      <dt>{name}</dt>
      <dd>{children}</dd>
    </div>
  );
}

/** One case of the troubleshooting article: what you see, and what to do. */
export function Case({ see, children }: { see: string; children: ReactNode }) {
  return (
    <section className="doc-case">
      <h3 id={headingPlace(see)} tabIndex={-1}>
        {see}
      </h3>
      {children}
    </section>
  );
}
