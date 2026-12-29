import { useLayoutEffect, useRef, useState, type ReactNode } from "react";

export type WireState = "ok" | "down" | "off";

type Wire = { key: string; path: string; x: number; y: number; state: WireState };

const HUB = "[data-wire-hub]";
const NODE = "[data-wire-node]";

/**
 * Draws one line from the hub to every node inside, like the graph in the
 * Redgres mark. A node that cannot be reached has a broken line that ends in the
 * failure diamond; the ring means "not set up". The lines only
 * repeat what the list says in words, so they are hidden from screen readers.
 * Without states there is no answer yet, and no line.
 */
export default function Wiring({ states, children }: { states: WireState[] | null; children: ReactNode }) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [wires, setWires] = useState<Wire[]>([]);
  const signature = states?.join();

  useLayoutEffect(() => {
    const root = ref.current;
    if (!root || !states) {
      return;
    }
    function measure() {
      const box = root!.getBoundingClientRect();
      const hub = root!.querySelector(HUB)?.getBoundingClientRect();
      if (!hub || box.width === 0) {
        setWires([]);
        return;
      }
      const nodes = Array.from(root!.querySelectorAll(NODE), (node) => node.getBoundingClientRect());
      const beside = nodes[0] !== undefined && nodes[0].left > hub.right;
      setWires(
        nodes.map((node, index) => {
          const x = Math.round(node.left - box.left);
          const y = Math.round(node.top - box.top + node.height / 2) + 0.5;
          let path: string;
          if (beside) {
            const fromX = Math.round(hub.right - box.left);
            const fromY = Math.round(hub.top - box.top + hub.height / 2) + 0.5;
            const middle = (fromX + x) / 2;
            path = `M${fromX} ${fromY}C${middle} ${fromY} ${middle} ${y} ${x} ${y}`;
          } else {
            const trunk = Math.round(hub.left - box.left + hub.width / 2) + 0.5;
            const from = Math.round(hub.bottom - box.top);
            path = `M${trunk} ${from}V${y - 12}Q${trunk} ${y} ${trunk + 12} ${y}H${x}`;
          }
          return { key: String(index), path, x, y, state: states![index] ?? "off" };
        }),
      );
    }
    measure();
    if (typeof ResizeObserver === "undefined") {
      return;
    }
    const observer = new ResizeObserver(measure);
    observer.observe(root);
    return () => observer.disconnect();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- the signature holds the states
  }, [signature]);

  return (
    <div className="wiring" ref={ref}>
      <svg className="wiring-lines" aria-hidden="true">
        {wires.map((wire, index) => (
          <g key={wire.key} className={`wire wire-${wire.state} wire-${index}`}>
            <path d={wire.path} pathLength={wire.state === "ok" ? 1 : undefined} />
            {wire.state === "down" ? (
              <rect x={wire.x - 4.5} y={wire.y - 4.5} width="9" height="9" rx="1.5" />
            ) : (
              <circle cx={wire.x} cy={wire.y} r="4.5" />
            )}
          </g>
        ))}
      </svg>
      {children}
    </div>
  );
}
