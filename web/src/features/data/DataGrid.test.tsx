import { fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import DataGrid, { type GridColumn, type GridRow } from "./DataGrid";

const columns: GridColumn[] = [
  { id: "id", label: "id", numeric: true, primaryKey: true, sortable: true },
  { id: "name", label: "name", editable: true, nullable: true, emptyText: true, sortable: true },
  { id: "size", label: "size", editable: true, nullable: true, numeric: true },
  { id: "on", label: "on", editable: true, boolean: true, nullable: false },
  { id: "meta", label: "meta", editable: true, long: true },
];

const rows: GridRow[] = Array.from({ length: 15 }, (_, index) => ({
  id: `r${index}`,
  label: `id ${index}`,
  number: index + 1,
  cells: [
    { value: String(index) },
    { value: `name ${index}`, cut: index === 3 },
    { value: index === 1 ? null : "7" },
    { value: "true" },
    { value: index === 0 ? "a\nb" : null },
  ],
}));

const onEdit = vi.fn();
const onOpen = vi.fn();

function Grid({ editable = true }: { editable?: boolean }) {
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  return (
    <DataGrid
      caption="Things"
      columns={columns}
      rows={rows}
      drafts={new Map()}
      onEdit={editable ? onEdit : undefined}
      onOpen={onOpen}
      chosen={chosen}
      onChoose={setChosen}
    />
  );
}

function at(row: number, column: number) {
  return document.querySelector<HTMLElement>(`[data-cell="${row}:${column}"]`) as HTMLElement;
}

function press(key: string, more: object = {}) {
  return fireEvent.keyDown(document.activeElement as HTMLElement, { key, ...more });
}

function editor() {
  return document.querySelector<HTMLInputElement>(".cell-editor input, .cell-editor select");
}

afterEach(() => vi.clearAllMocks());

it("gives a column its part of the room, with the whole value in the title", () => {
  const long = "session:".repeat(40);
  render(
    <DataGrid
      caption="Keys"
      columns={[
        { id: "key", label: "Key", opens: true, fill: 70 },
        { id: "type", label: "Type" },
      ]}
      rows={[{ id: "a", label: "a", cells: [{ value: long, lead: "shop:" }, { value: "string" }] }]}
      drafts={new Map()}
    />,
  );
  const [key, type] = screen.getAllByRole("cell");
  expect(screen.getByRole("columnheader", { name: "Key" })).toHaveStyle({ width: "70%" });
  expect(key).toHaveClass("grid-fill");
  expect(key).toHaveAttribute("title", `shop:${long}`);
  expect(type).not.toHaveAttribute("title");
});

describe("moving through the grid", () => {
  it("has one Tab stop that follows the arrow keys", () => {
    render(<Grid />);
    const stops = () => Array.from(document.querySelectorAll('[data-cell][tabindex="0"]')).map((node) => node.getAttribute("data-cell"));
    expect(stops()).toEqual(["1:0"]);
    at(1, 0).focus();
    press("ArrowRight");
    press("ArrowDown");
    expect(at(2, 1)).toHaveFocus();
    expect(stops()).toEqual(["2:1"]);
    press("End");
    expect(at(2, 6)).toHaveFocus();
    press("ArrowRight");
    expect(at(2, 6)).toHaveFocus();
    press("PageDown");
    expect(at(12, 6)).toHaveFocus();
    press("PageDown");
    expect(at(15, 6)).toHaveFocus();
    press("Home", { ctrlKey: true });
    expect(at(1, 0)).toHaveFocus();
    press("ArrowUp");
    // The column names belong to the grid too, for sorting without a mouse.
    expect(at(0, 0)).toHaveFocus();
  });

  it("steps over the head of the open buttons, which holds nothing", () => {
    render(<Grid />);
    at(0, 0).focus();
    press("ArrowRight");
    expect(at(0, 2)).toHaveFocus();
    press("ArrowLeft");
    expect(at(0, 0)).toHaveFocus();
  });

  it("says how many rows there are in all, and which ones these are", () => {
    render(<DataGrid caption="Things" columns={columns} rows={rows} rowCount={12873} drafts={new Map()} />);
    expect(screen.getByRole("grid")).toHaveAttribute("aria-rowcount", "12874");
    expect(at(3, 0).closest("tr")).toHaveAttribute("aria-rowindex", "4");
  });

  it("copies the value of the cell and not a cut one", () => {
    const writeText = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    render(<Grid />);
    at(1, 3).focus();
    press("c", { ctrlKey: true });
    expect(writeText).toHaveBeenLastCalledWith("name 0");
    at(4, 3).focus();
    press("c", { ctrlKey: true });
    expect(writeText).toHaveBeenCalledTimes(1);
    Reflect.deleteProperty(navigator, "clipboard");
  });
});

describe("changing a cell", () => {
  it("takes the text with Enter and stays on the cell", () => {
    render(<Grid />);
    at(1, 3).focus();
    press("Enter");
    expect(editor()).toHaveFocus();
    expect(editor()).toHaveAccessibleName("name of id 0");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "new" } });
    press("Enter");
    expect(onEdit).toHaveBeenCalledExactlyOnceWith(rows[0], columns[1], "new");
    expect(editor()).toBeNull();
    expect(at(1, 3)).toHaveFocus();
  });

  it("starts with what is typed on the cell, in place of the old value", () => {
    render(<Grid />);
    at(1, 3).focus();
    // Space would scroll the page away from the cell.
    expect(press(" ")).toBe(false);
    press("a", { ctrlKey: true });
    press("ArrowDown", { shiftKey: true });
    at(1, 3).focus();
    expect(editor()).toBeNull();
    press("x");
    expect(editor()).toHaveValue("x");
    press("Enter");
    expect(onEdit).toHaveBeenCalledExactlyOnceWith(rows[0], columns[1], "x");
    // Cells that open the row do so with Enter and not by accident.
    at(1, 6).focus();
    press("x");
    expect(editor()).toBeNull();
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("leaves the cell as it was with Escape, and without typing", () => {
    render(<Grid />);
    at(1, 3).focus();
    press("Enter");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "new" } });
    press("Escape");
    press("F2");
    press("Enter");
    expect(onEdit).not.toHaveBeenCalled();
    expect(at(1, 3)).toHaveFocus();
  });

  it("goes on to the next cell with Tab", () => {
    render(<Grid />);
    at(2, 3).focus();
    press("Enter");
    press("Tab");
    expect(at(2, 4)).toHaveFocus();
    press("Enter");
    press("Tab", { shiftKey: true });
    expect(at(2, 3)).toHaveFocus();
  });

  it("means empty text in a text column and NULL in the others", () => {
    render(<Grid />);
    at(1, 3).focus();
    press("Enter");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "" } });
    press("Enter");
    expect(onEdit).toHaveBeenLastCalledWith(rows[0], columns[1], "");
    at(1, 4).focus();
    press("Enter");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "" } });
    press("Enter");
    expect(onEdit).toHaveBeenLastCalledWith(rows[0], columns[2], null);
    at(1, 3).focus();
    press("Enter");
    fireEvent.click(screen.getByRole("button", { name: "NULL" }));
    expect(onEdit).toHaveBeenLastCalledWith(rows[0], columns[1], null);
  });

  it("keeps what was typed when focus goes elsewhere", () => {
    render(<Grid />);
    at(1, 3).focus();
    press("Enter");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "new" } });
    fireEvent.blur(editor() as HTMLInputElement);
    expect(onEdit).toHaveBeenCalledExactlyOnceWith(rows[0], columns[1], "new");
  });

  it("does not take the Enter that ends a composition", () => {
    render(<Grid />);
    at(1, 3).focus();
    press("Enter");
    fireEvent.change(editor() as HTMLInputElement, { target: { value: "に" } });
    press("Enter", { isComposing: true });
    expect(onEdit).not.toHaveBeenCalled();
    expect(editor()).toHaveFocus();
  });

  it("offers only true and false when a value is needed", () => {
    render(<Grid />);
    at(1, 5).focus();
    press("Enter");
    expect(
      within(editor() as HTMLElement)
        .getAllByRole("option")
        .map((node) => node.textContent),
    ).toEqual(["true", "false"]);
  });

  it("opens the row for a cut value, a long type, a column that cannot change and a grid that only reads", () => {
    const view = render(<Grid />);
    for (const [row, column] of [
      [4, 3],
      [1, 6],
      [1, 2],
    ]) {
      at(row, column).focus();
      press("Enter");
      expect(editor()).toBeNull();
      expect(onOpen).toHaveBeenLastCalledWith(rows[row - 1], columns[column - 2].id, at(row, column));
    }
    expect(onOpen).toHaveBeenCalledTimes(3);
    view.unmount();
    render(<Grid editable={false} />);
    expect(screen.getByRole("grid")).toHaveAttribute("aria-readonly", "true");
    at(1, 3).focus();
    press("Enter");
    expect(editor()).toBeNull();
    expect(onOpen).toHaveBeenCalledTimes(4);
  });

  it("chooses a cell with the first click and changes it with the second", () => {
    render(<Grid />);
    fireEvent.mouseDown(at(1, 3));
    at(1, 3).focus();
    fireEvent.click(at(1, 3));
    expect(editor()).toBeNull();
    fireEvent.mouseDown(at(1, 3));
    fireEvent.click(at(1, 3));
    expect(editor()).toHaveFocus();
  });

  it("changes a cell with a double click, which also selects a word, and leaves dragged text alone", () => {
    render(<Grid />);
    const select = () => window.getSelection()?.selectAllChildren(at(1, 3));
    // fireEvent.click drops "detail", the number of clicks in a row.
    const click = (detail: number) => fireEvent(at(1, 3), new MouseEvent("click", { bubbles: true, cancelable: true, detail }));
    fireEvent.mouseDown(at(1, 3));
    at(1, 3).focus();
    click(1);
    fireEvent.mouseDown(at(1, 3));
    select();
    click(1);
    expect(editor()).toBeNull();
    fireEvent.mouseDown(at(1, 3));
    select();
    click(2);
    expect(editor()).toHaveFocus();
    expect(String(window.getSelection())).toBe("");
  });
});

describe("selecting rows", () => {
  it("shows a part of the page as neither all nor none", () => {
    render(<Grid />);
    const all = screen.getByRole("checkbox", { name: "Select all rows on this page" }) as HTMLInputElement;
    fireEvent.click(screen.getByRole("checkbox", { name: "Select id 2" }));
    expect(all.indeterminate).toBe(true);
    fireEvent.click(all);
    expect(all.checked).toBe(true);
    expect(document.querySelectorAll('tr[aria-selected="true"]')).toHaveLength(15);
    fireEvent.click(all);
    expect(document.querySelectorAll('tr[aria-selected="true"]')).toHaveLength(0);
  });
});
