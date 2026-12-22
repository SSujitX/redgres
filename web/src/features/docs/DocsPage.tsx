import { useEffect, useRef, type ReactNode } from "react";
import Icon from "../../components/icons";
import { docArticles, lookupDoc, type DocArticleId } from "./catalog";

type DocsPageProps = {
  focusArticle?: string | null;
  focusNonce?: number;
  onSelectArticle: (id: string) => void;
  onBack: () => void;
};

export default function DocsPage({
  focusArticle = null,
  focusNonce = 0,
  onSelectArticle,
  onBack,
}: DocsPageProps) {
  const article = focusArticle ? lookupDoc(focusArticle) : undefined;
  const articleRef = useRef<HTMLElement>(null);
  const listRef = useRef<HTMLUListElement>(null);
  /** The article to return to in the list after "Back to documentation". */
  const returnTo = useRef<string | null>(null);

  useEffect(() => {
    if (article) {
      articleRef.current?.focus({ preventScroll: true });
      if (window.scrollY > 0) {
        window.scrollTo(0, 0);
      }
      return;
    }
    if (returnTo.current !== null) {
      listRef.current?.querySelector<HTMLButtonElement>(`[data-article="${returnTo.current}"]`)?.focus();
      returnTo.current = null;
    }
  }, [article, focusNonce]);

  return (
    <article className={article ? "docs-page docs-page-reading" : "docs-page"}>
      <div className="docs-index">
        <header className="page-header">
          {article ? <h2>Documentation</h2> : <h1>Documentation</h1>}
          <p>Short notes on what this console does, and what it leaves to you.</p>
        </header>
        <ul ref={listRef} className="docs-list" aria-label="Articles">
          {docArticles.map((item) => (
            <li key={item.id}>
              <button
                type="button"
                className="docs-link"
                data-article={item.id}
                aria-current={article?.id === item.id ? "true" : undefined}
                aria-labelledby={`doc-title-${item.id}`}
                aria-describedby={`doc-summary-${item.id}`}
                onClick={() => onSelectArticle(item.id)}
              >
                <span id={`doc-title-${item.id}`} className="docs-link-title">
                  {item.title}
                </span>
                <span id={`doc-summary-${item.id}`} className="docs-link-summary">
                  {item.summary}
                </span>
              </button>
            </li>
          ))}
        </ul>
      </div>
      {article ? (
        <section ref={articleRef} className="doc-article" aria-label="Article" tabIndex={-1}>
          <button
            type="button"
            className="text-button quiet-button docs-back"
            onClick={() => {
              returnTo.current = article.id;
              onBack();
            }}
          >
            <Icon name="arrow-left" size={16} />
            Back to documentation
          </button>
          <h1>{article.title}</h1>
          <ArticleBody id={article.id} />
        </section>
      ) : null}
    </article>
  );
}

function ArticleBody({ id }: { id: DocArticleId }) {
  switch (id) {
    case "using-search":
      return <UsingSearchArticle />;
    case "postgres-databases":
      return <PostgresDatabasesArticle />;
    case "redis-acl-users":
      return <RedisAclUsersArticle />;
    case "credentials":
      return <CredentialsArticle />;
  }
}

function Term({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div>
      <dt>{name}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function UsingSearchArticle() {
  return (
    <>
      <p className="doc-lead">
        Search finds pages, project databases, Redis ACL users and these notes. It only opens things: it never drops,
        truncates, deletes, reveals or rotates anything, and it never shows a password.
      </p>
      <h2>Open it</h2>
      <p>
        Press <kbd>/</kbd> or <kbd>Ctrl</kbd> <kbd>K</kbd> (<kbd>⌘</kbd> <kbd>K</kbd> on a Mac) when you are not typing
        in a field, or use Search in the top bar. Move through the results with the arrow keys and open one with{" "}
        <kbd>Enter</kbd>.
      </p>
      <h2>What it searches</h2>
      <dl className="doc-terms">
        <Term name="PostgreSQL databases">The project databases you can manage, asked from the server.</Term>
        <Term name="Redis ACL users">Users that are not protected, asked from the server.</Term>
        <Term name="Navigation">The pages of this console.</Term>
        <Term name="Documentation">These articles, by title and subject.</Term>
      </dl>
    </>
  );
}

function PostgresDatabasesArticle() {
  return (
    <>
      <p className="doc-lead">
        The Databases page lists the project databases you can manage. Templates and other protected databases are left
        out. Select one to see its owner, size, connections, tables and rows.
      </p>
      <h2>Tables and rows</h2>
      <p>
        Open a table to page through its rows. You can search within a table; the search is bounded, so it cannot run
        away on a large one. Selecting another database closes the table.
      </p>
      <h2>Create a database</h2>
      <p>
        Redgres generates the password and saves it in the encrypted vault. A ticket shows it once the database exists,
        and Reveal shows it again whenever you need it.
      </p>
      <h2>Actions on a database</h2>
      <dl className="doc-terms">
        <Term name="Reveal">Shows the saved password, when the vault has one.</Term>
        <Term name="Rotate">
          Issues and saves a new password. The old one stops working, so update every application.
        </Term>
        <Term name="Duplicate">
          Copies the database. Active connections to the source are ended first. When the copy is done, use Reveal to
          see its password.
        </Term>
        <Term name="Truncate, Drop and Delete selected rows">
          Remove data. They stay off until you enable them on the server, and each asks for a typed confirmation and
          your Redgres password.
        </Term>
      </dl>
      <p>Security overview is a separate page for checking roles and connections. It changes nothing.</p>
    </>
  );
}

function RedisAclUsersArticle() {
  return (
    <>
      <p className="doc-lead">
        An ACL user is a Redis login with its own password, its own keys and its own list of commands. Give each
        application one, so that a leaked password opens only that application&apos;s keys.
      </p>
      <h2>Create a user</h2>
      <p>
        Choose a username, a key prefix and a permission preset: Cache read/write, Read only, Queue/worker, or Custom
        from the tested command list. New users are enabled at once.
      </p>
      <p>
        The password appears once, in a ticket. Redgres does not keep it, so copy it before you dismiss the ticket. If
        it is lost, rotate it.
      </p>
      <h2>Actions on a user</h2>
      <dl className="doc-terms">
        <Term name="Edit permissions">Changes the key prefix and the commands. The password stays the same.</Term>
        <Term name="Rotate">Issues a new password in a one-time ticket. The old one stops working immediately.</Term>
        <Term name="Disable">Blocks new sign-ins until you enable the user again. Open connections stay.</Term>
        <Term name="Delete">
          Removes the user and ends its connections. Its keys stay. You type the username and your Redgres password
          to confirm.
        </Term>
      </dl>
      <h2>Protected and limited users</h2>
      <p>
        Protected users, such as <code>default</code>, can be inspected but not changed here. Limited means that a user
        has rules Redgres cannot model exactly, so what you see may be incomplete.
      </p>
      <h2>After a Redis restart</h2>
      <p>
        Redis keeps what you change here only if it runs with an ACL file. When it has none, Redgres says so after each change,
        and that change is lost when Redis restarts.
      </p>
    </>
  );
}

function CredentialsArticle() {
  return (
    <>
      <p className="doc-lead">
        PostgreSQL passwords are kept and can be shown again. Redis passwords are not: you see each one once.
      </p>
      <h2>PostgreSQL</h2>
      <p>
        Project passwords are stored in the encrypted vault. Reveal shows a saved password. Rotate replaces it, and the
        old one stops working, so update every application.
      </p>
      <h2>Redis</h2>
      <p>
        Creating a user or rotating its password shows the password in that ticket only. There is no Reveal. If you
        dismissed the ticket too early, rotate again.
      </p>
      <h2>Tickets</h2>
      <p>
        A ticket lives in the memory of this browser tab. Dismissing it, leaving the page or signing out clears it.
        Redgres never writes passwords to browser storage.
      </p>
      <p>
        What you copy stays in the clipboard of your computer, outside Redgres. Do not paste passwords into Search.
      </p>
    </>
  );
}
