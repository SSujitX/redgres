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
  /** The article that was open, to return to its place in the list. */
  const shown = useRef<string | null>(null);

  useEffect(() => {
    if (article) {
      shown.current = article.id;
      articleRef.current?.focus({ preventScroll: true });
      if (window.scrollY > 0) {
        window.scrollTo(0, 0);
      }
      return;
    }
    if (shown.current !== null) {
      listRef.current?.querySelector<HTMLButtonElement>(`[data-article="${shown.current}"]`)?.focus();
      shown.current = null;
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
            onClick={onBack}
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
    case "redis-keys":
      return <RedisKeysArticle />;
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
      <p>To find a row or a Redis key, use the search field above the rows or the keys.</p>
    </>
  );
}

function PostgresDatabasesArticle() {
  return (
    <>
      <p className="doc-lead">
        The Databases page lists the project databases you can manage. Templates and other protected databases are left
        out. Open one to see its connection URLs, its tables and, below them, the rows of the table you choose.
      </p>
      <h2>Change rows</h2>
      <p>
        Double-click a cell, or select it and type. What you enter is marked and waits: nothing is saved until you
        choose Review and save, see every old value next to the new one, and enter your Redgres password. If someone
        changed the same row in the meantime, nothing is saved and Redgres says so.
      </p>
      <dl className="doc-terms">
        <Term name="Open row">Shows one row as a form, with its long values whole. It stands at the start of a row.</Term>
        <Term name="Add row">
          Fills in a new row. A field you leave empty gets the value it names, such as the column&apos;s default.
        </Term>
        <Term name="Delete rows">Tick the rows first. You type the name of the table and your Redgres password.</Term>
      </dl>
      <p>Redgres keeps no copy of what you overwrite or delete.</p>
      <h2>What is allowed</h2>
      <p>
        Changing and deleting data starts turned off. The first time you try, Redgres asks for your password to turn it
        on. The switches are under System, and the settings of the server can forbid a change for good.
      </p>
      <h2>Create a database</h2>
      <p>
        Redgres generates the password and saves it in the encrypted vault. A ticket shows it once the database exists,
        and Reveal shows it again whenever you need it.
      </p>
      <h2>Actions on a database</h2>
      <p>Truncate and Drop are under Settings and data removal, above the tables.</p>
      <dl className="doc-terms">
        <Term name="Reveal">Shows the saved password, when the vault has one.</Term>
        <Term name="Rotate">
          Issues and saves a new password. The old one stops working, so update every application.
        </Term>
        <Term name="Duplicate">
          Copies the database. Active connections to the source are ended first. When the copy is done, use Reveal to
          see its password.
        </Term>
        <Term name="Empty table and Truncate">
          Remove every row of one table, or of all tables. The tables stay. You type the name and your Redgres password.
        </Term>
        <Term name="Drop">
          Deletes the database. It also needs a backup from the last 24 hours that passed its restore test and was copied
          off this server.
        </Term>
      </dl>
      <p>Security overview is a separate page for checking roles and connections. It changes nothing.</p>
    </>
  );
}

function RedisKeysArticle() {
  return (
    <>
      <p className="doc-lead">
        The Keys page shows what your applications store in Redis. Names are grouped at their colons, so{" "}
        <code>storefront:session:81</code> stands under <code>storefront:</code> and then <code>session:</code>.
      </p>
      <h2>Find a key</h2>
      <p>
        Open a group, or search for a part of the name. In a large Redis a search looks through a part of the keys at a
        time; Load more goes on from there.
      </p>
      <h2>Change a value</h2>
      <p>
        Open a key to see everything in it. Double-click a value, or select it and type. Changes wait until you choose
        Review and save, and need your Redgres password. If an application changed the same value in the meantime,
        nothing is saved. The expiry time of a key stays as it is unless you change it.
      </p>
      <dl className="doc-terms">
        <Term name="Add field or member">For hashes, sets and sorted sets.</Term>
        <Term name="Remove">Tick fields, members or stream entries. The review lists them before anything happens.</Term>
        <Term name="Change expiry">Sets when Redis removes the key by itself, or that it never does.</Term>
        <Term name="Delete key">Removes the key at once. To delete several, tick them in the list.</Term>
      </dl>
      <p>
        Like all changes to stored data, this starts turned off. The first time you try, Redgres asks for your password
        to turn it on.
      </p>
      <h2>What cannot be changed here</h2>
      <p>
        Values that are not plain text, and very long ones, can be read but not changed. Items cannot be added to a list
        or removed from it, and new keys come from your applications.
      </p>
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
