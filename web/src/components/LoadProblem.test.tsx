import { act, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { expect, it, vi } from "vitest";
import LoadProblem from "./LoadProblem";

let answer = () => {};

function Part({ dialog = false }: { dialog?: boolean }) {
  const [problem, setProblem] = useState(true);
  answer = () => setProblem(false);
  const content = (
    <>
      <h2>Tables</h2>
      {problem ? <LoadProblem text="PostgreSQL did not answer." onRetry={() => setProblem(false)} /> : <p>Loading.</p>}
      <button type="button">Another</button>
    </>
  );
  return dialog ? (
    <div role="dialog" aria-label="A row" tabIndex={-1}>
      {content}
    </div>
  ) : (
    <article>
      <h1>Databases</h1>
      <section>{content}</section>
    </article>
  );
}

it("says what is wrong, with one button that asks again", () => {
  const onRetry = vi.fn();
  render(<LoadProblem text="PostgreSQL did not answer." onRetry={onRetry} />);
  expect(screen.getByRole("alert")).toHaveTextContent(/^PostgreSQL did not answer\.$/);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(onRetry).toHaveBeenCalledTimes(1);
});

it("leaves the focus at the part it belongs to, and does not scroll", () => {
  const focus = vi.spyOn(HTMLElement.prototype, "focus");
  render(<Part />);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Tables" })).toHaveFocus();
  expect(focus.mock.calls.every(([options]) => options?.preventScroll === true)).toBe(true);
  focus.mockRestore();
});

it("leaves the focus there too when an answer comes by itself", async () => {
  render(<Part />);
  screen.getByRole("button", { name: "Try again" }).focus();
  act(answer);
  await screen.findByText("Loading.");
  expect(screen.getByRole("heading", { name: "Tables" })).toHaveFocus();
});

it("does not take the focus from somewhere else", async () => {
  render(<Part />);
  screen.getByRole("button", { name: "Another" }).focus();
  act(answer);
  await screen.findByText("Loading.");
  expect(screen.getByRole("button", { name: "Another" })).toHaveFocus();
});

it("keeps the focus inside a dialog", () => {
  render(<Part dialog />);
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(screen.getByRole("dialog")).toHaveFocus();
});
