/** Room around the picture, which a camera needs to find it. */
const quiet = 4;

/** A QR code from its rows of 0 and 1. Always dark on white: many apps cannot read it the other way round. */
export default function QrPicture({ rows, label }: { rows: string[]; label: string }) {
  const size = rows.length + 2 * quiet;
  // One run of dark squares is one piece, so that no hairlines show between them.
  const path = rows
    .flatMap((row, y) => Array.from(row.matchAll(/1+/g), (run) => `M${run.index + quiet} ${y + quiet}h${run[0].length}v1h-${run[0].length}z`))
    .join("");
  return (
    <svg className="qr-picture" viewBox={`0 0 ${size} ${size}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={size} height={size} />
      <path d={path} />
    </svg>
  );
}
