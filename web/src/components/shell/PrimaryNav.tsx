import { useId, type ReactNode } from "react";
import { useFileSender } from "../../features/backups/fileSender";
import { useTerminal } from "../../features/terminal/session";
import { navEntries, treeOf, visibleNavEntries, type NavEntry, type SectionId, type TreeId } from "../../nav";
import Icon, { TreeMark } from "../icons";
import PageLink from "./PageLink";

const groups = [...new Set(navEntries.map((entry) => entry.group))];

type PrimaryNavProps = {
  section: SectionId;
  /** The trees whose pages are folded away. */
  folded: readonly TreeId[];
  /** The version of Redgres that is out and not installed, or empty. */
  newVersion?: string;
  onFold: (tree: TreeId, fold: boolean) => void;
  onSelect: (id: SectionId) => void;
};

export default function PrimaryNav({ section, folded, newVersion = "", onFold, onSelect }: PrimaryNavProps) {
  const shellPhase = useTerminal().phase;
  const shellOpen = shellPhase === "open" || shellPhase === "connecting" || shellPhase === "lost";
  const { sending, error: fileWaits } = useFileSender();

  /** What a page has to tell from the menu. While its tree is folded away, the name of the tree tells it. */
  function mark(id: SectionId) {
    if (id === "terminal" && shellOpen) {
      return <NavMark key={id} kind="open" text="a shell is open" />;
    }
    if (id === "backups" && sending) {
      return <NavMark key={id} kind="open" text="a file is being sent" />;
    }
    if (id === "backups" && fileWaits) {
      return <NavMark key={id} kind="new" text="a file waits for you" />;
    }
    return id === "updates" && newVersion ? <NavMark key={id} kind="new" text={`Redgres ${newVersion} is out`} /> : null;
  }

  function link(entry: NavEntry) {
    const current = section === entry.id || (entry.id === "api-keys" && section === "api-reference");
    const content = (
      <>
        <Icon name={entry.icon} solid={current} />
        <span className="nav-item-label">{entry.label}</span>
        {mark(entry.id)}
      </>
    );
    if (entry.id === "postgres-create") {
      return (
        <button
          key={entry.id}
          type="button"
          className="nav-item nav-item-action"
          title={entry.label}
          onClick={() => onSelect(entry.id)}
        >
          {content}
        </button>
      );
    }
    return (
      <PageLink
        key={entry.id}
        id={entry.id}
        current={current}
        className={["nav-item", current ? "nav-item-active" : "", entry.service ? `nav-item-${entry.service}` : ""]
          .filter(Boolean)
          .join(" ")}
        onSelect={onSelect}
      >
        {content}
      </PageLink>
    );
  }

  return (
    <nav className="app-nav" aria-label="Primary">
      {groups.map((group) => {
        const entries = visibleNavEntries(section).filter((entry) => entry.group === group);
        const tree = entries[0] ? treeOf(entries[0].id) : null;
        if (!tree) {
          return (
            <div key={group} className="nav-group">
              {entries.map(link)}
            </div>
          );
        }
        const open = !folded.includes(tree);
        return (
          <NavTree
            key={group}
            tree={tree}
            name={group}
            open={open}
            current={treeOf(section) === tree}
            marks={open ? null : entries.map((entry) => mark(entry.id))}
            onToggle={() => onFold(tree, open)}
          >
            {entries.map(link)}
          </NavTree>
        );
      })}
    </nav>
  );
}

/** `open`: something goes on while another page is shown, such as a shell. `new`: news, such as a release. Its text is for the pointer and the screen reader. */
function NavMark({ kind, text }: { kind: "open" | "new"; text: string }) {
  return (
    <span className={`nav-item-mark nav-item-${kind}`} title={text.charAt(0).toUpperCase() + text.slice(1)}>
      <span className="visually-hidden">, {text}</span>
    </span>
  );
}

type NavTreeProps = {
  tree: TreeId;
  name: string;
  open: boolean;
  /** One of its pages is shown. While they are folded away, the name stands for that page. */
  current: boolean;
  /** The marks of its pages, while they are folded away. */
  marks: ReactNode;
  onToggle: () => void;
  children: ReactNode;
};

/** A name with its pages on branches below it. The rail has no room for names, so there it shows them all. */
function NavTree({ tree, name, open, current, marks, onToggle, children }: NavTreeProps) {
  const id = useId();
  const standsIn = current && !open;
  return (
    <div className={open ? "nav-group nav-tree" : "nav-group nav-tree nav-tree-folded"}>
      <button
        type="button"
        className={standsIn ? "nav-item nav-tree-name nav-item-active" : "nav-item nav-tree-name"}
        aria-expanded={open}
        aria-controls={id}
        aria-current={standsIn ? "true" : undefined}
        onClick={onToggle}
      >
        <TreeMark tree={tree} />
        {name}
        {marks}
        <Icon name="chevron-right" size={14} />
      </button>
      <span className="nav-tree-mark" aria-hidden="true">
        <TreeMark tree={tree} size={14} />
      </span>
      <div id={id} className="nav-tree-pages" role="group" aria-label={name}>
        <div>{children}</div>
      </div>
    </div>
  );
}
