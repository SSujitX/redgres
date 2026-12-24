import type { ToolLinks } from "../../api/auth";
import type { ExpertTool } from "../../api/tools";
import { useToolLaunch } from "./useToolLaunch";

const tools: { id: ExpertTool; name: string }[] = [
  { id: "pgadmin", name: "pgAdmin" },
  { id: "redisinsight", name: "Redis Insight" },
];

/** The short way to the tools, on Overview. Everything else about them is on their own pages. */
export default function ExpertToolsSection({ csrf, toolLinks }: { csrf: string; toolLinks: ToolLinks }) {
  const { opening, error, open } = useToolLaunch(csrf);
  const ready = tools.filter((tool) => toolLinks[tool.id]);
  if (ready.length === 0) {
    return null;
  }
  return (
    <div className="expert-tools-compact">
      {ready.map((tool) => (
        <button
          key={tool.id}
          type="button"
          className="text-button"
          disabled={opening !== null}
          onClick={() => void open(tool.id)}
        >
          {opening === tool.id ? `Opening ${tool.name}` : `Open ${tool.name}`}
        </button>
      ))}
      {error ? (
        <p className="form-warning" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
