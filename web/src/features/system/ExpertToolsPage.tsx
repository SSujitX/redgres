import type { ExpertToolsStatus, ToolLinks } from "../../api/auth";
import type { ExpertTool } from "../../api/tools";
import ExpertToolsSection from "./ExpertToolsSection";

export default function ExpertToolsPage({
  csrf,
  toolLinks,
  expertTools = {},
}: {
  /** The one tool this page is about. */
  tool: ExpertTool;
  csrf: string;
  toolLinks: ToolLinks;
  expertTools?: ExpertToolsStatus;
}) {
  return (
    <article className="expert-tools-page">
      <header className="page-header">
        <h1>Expert tools</h1>
        <p>For work this console does not do: queries, table structure, live commands.</p>
      </header>
      <ExpertToolsSection csrf={csrf} toolLinks={toolLinks} expertTools={expertTools} variant="full" />
    </article>
  );
}
