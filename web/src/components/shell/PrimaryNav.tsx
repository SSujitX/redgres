import { useId, type ReactNode } from "react";
import { useTerminal } from "../../features/terminal/session";
import { navEntries, treeOf, visibleNavEntries, type NavEntry, type SectionId, type TreeId } from "../../nav";
import Icon, { TreeMark } from "../icons";
import PageLink from "./PageLink";

const groups = [...new Set(navEntries.map((entry) => entry.group))];

type PrimaryNavProps = {
  section: SectionId;
  /** The trees whose pages are folded away. */
  folded: readonly TreeId[];
  onFold: (tree: TreeId, fold: boolean) => void;
  onSelect: (id: SectionId) => void;
};

export default function PrimaryNav({ section, folded, onFold, onSelect }: PrimaryNavProps) {
  const shellPhase = useTerminal().phase;
  const shellOpen = shellPhase === "open" || shellPhase === "connecting" || shellPhase === "lost";

  function link(entry: NavEntry) {
    const current = section === entry.id || (entry.id === "api-keys" && section === "api-reference");
    const content = (
      <>
        <Icon name={entry.icon} solid={current} />
        <span className="nav-item-label">{entry.label}</span>
        {entry.id === "terminal" && shellOpen ? <ShellMark /> : null}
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
            shell={shellOpen && entries.some((entry) => entry.id === "terminal")}
            onToggle={() => onFold(tree, open)}
          >
            {entries.map(link)}
          </NavTree>
        );
      })}
    </nav>
  );
}

/** A shell is open and stays open while another page is shown. */
function ShellMark() {
  return (
    <span className="nav-item-open" title="A shell is open">
      <span className="visually-hidden">, a shell is open</span>
    </span>
  );
}

type NavTreeProps = {
  tree: TreeId;
  name: string;
  open: boolean;
  /** One of its pages is shown. While they are folded away, the name stands for that page. */
  current: boolean;
  /** One of its pages holds an open shell. The name says so while that page is folded away. */
  shell: boolean;
  onToggle: () => void;
  children: ReactNode;
};

/** A name with its pages on branches below it. The rail has no room for names, so there it shows them all. */
function NavTree({ tree, name, open, current, shell, onToggle, children }: NavTreeProps) {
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
        {shell && !open ? <ShellMark /> : null}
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
