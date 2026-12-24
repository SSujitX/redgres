import { useEffect, useMemo, useRef } from "react";
import Icon from "../../components/icons";
import { articleBodies } from "./articles";
import { DocsContext } from "./articleParts";
import { docArticles, docGroups, lookupDoc, type DocArticle } from "./catalog";

type DocsPageProps = {
  focusArticle?: string | null;
  /** The heading or command to show in the article. */
  focusPlace?: string | null;
  focusNonce?: number;
  onSelectArticle: (id: string, place?: string) => void;
  onBack: () => void;
  /** Puts a command into the terminal, without running it. */
  onTryCommand?: (text: string) => void;
};

export default function DocsPage({
  focusArticle = null,
  focusPlace = null,
  focusNonce = 0,
  onSelectArticle,
  onBack,
  onTryCommand,
}: DocsPageProps) {
  const article = focusArticle ? lookupDoc(focusArticle) : undefined;
  const articleRef = useRef<HTMLElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  /** The article that was open, to return to its place in the list. */
  const shown = useRef<string | null>(null);
  const select = useRef(onSelectArticle);
  select.current = onSelectArticle;

  useEffect(() => {
    if (article) {
      shown.current = article.id;
      showInList(listRef.current, article.id);
      if (focusPlace && goTo(articleRef.current, focusPlace)) {
        return;
      }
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
  }, [article, focusPlace, focusNonce]);

  const context = useMemo(
    () => ({
      article: article?.id ?? null,
      open: (id: string, place?: string) => select.current(id, place),
      jump: (place: string) => void goTo(articleRef.current, place),
      onTry: onTryCommand,
    }),
    [article, onTryCommand],
  );

  const Body = article ? articleBodies[article.id] : null;
  const GroupTitle = article ? "h3" : "h2";

  return (
    <DocsContext.Provider value={context}>
      <article className={article ? "docs-page docs-page-reading" : "docs-page"}>
        <div className="docs-index" ref={listRef}>
          <header className="page-header">
            {article ? <h2>Documentation</h2> : <h1>Documentation</h1>}
            <p>How to use this console and look after this server, step by step.</p>
          </header>
          {docGroups.map((group) => (
            <section key={group.id} className="docs-group">
              <GroupTitle id={`docs-group-${group.id}`} className="docs-group-title">
                {group.title}
              </GroupTitle>
              <ul className="docs-list" aria-labelledby={`docs-group-${group.id}`}>
                {docArticles
                  .filter((item) => item.group === group.id)
                  .map((item) => (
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
            </section>
          ))}
        </div>
        {article && Body ? (
          <section ref={articleRef} className="doc-article" aria-label="Article" tabIndex={-1}>
            <button type="button" className="text-button quiet-button docs-back" onClick={onBack}>
              <Icon name="arrow-left" size={16} />
              Back to documentation
            </button>
            <h1>{article.title}</h1>
            {/* Opened again, it starts anew: a filter typed before must not hide the command Search leads to. */}
            <Body key={`${article.id} ${focusNonce}`} />
            <Neighbours article={article} onSelect={onSelectArticle} />
          </section>
        ) : null}
      </article>
    </DocsContext.Provider>
  );
}

/** The articles before and after this one, in the order of the contents. */
function Neighbours({ article, onSelect }: { article: DocArticle; onSelect: (id: string) => void }) {
  const at = docArticles.indexOf(article);
  const previous = docArticles[at - 1];
  const next = docArticles[at + 1];
  return (
    <nav className="doc-neighbours" aria-label="More articles">
      {previous ? (
        <button type="button" onClick={() => onSelect(previous.id)}>
          <span>Previous</span> <b>{previous.title}</b>
        </button>
      ) : null}
      {next ? (
        <button type="button" className="doc-next" onClick={() => onSelect(next.id)}>
          <span>Next</span> <b>{next.title}</b>
        </button>
      ) : null}
    </nav>
  );
}

function goTo(root: HTMLElement | null, place: string): boolean {
  const target = root?.querySelector<HTMLElement>(`[id="${place}"]`);
  if (!target) {
    return false;
  }
  target.focus({ preventScroll: true });
  target.scrollIntoView?.({ block: "start" });
  if (target.matches(".doc-command")) {
    markFound(root, target);
  }
  return true;
}

/** One of the last commands cannot scroll to the top, so what was found is marked until the next press. */
function markFound(root: HTMLElement | null, target: HTMLElement) {
  const clear = () => root?.querySelector("[data-found]")?.removeAttribute("data-found");
  clear();
  target.setAttribute("data-found", "");
  document.addEventListener("pointerdown", clear, { once: true, capture: true });
}

/** The list fades out over its last lines, as far as there is more below, and at most this far (components.css). */
const fade = 40;

/** Beside an article the contents scroll on their own. The page itself must not move. */
function showInList(list: HTMLElement | null, id: string) {
  const entry = list?.querySelector<HTMLElement>(`[data-article="${id}"]`);
  if (!list || !entry || list.scrollHeight <= list.clientHeight) {
    return;
  }
  const view = list.getBoundingClientRect();
  const box = entry.getBoundingClientRect();
  const below = list.scrollHeight - list.clientHeight - list.scrollTop;
  if (box.top < view.top || box.bottom > view.bottom - Math.min(fade, below)) {
    list.scrollTop += box.top - view.top - view.height / 3;
  }
}
