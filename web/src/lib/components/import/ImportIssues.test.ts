import { describe, it, expect } from "vitest";
import { render, screen, fireEvent, within } from "@testing-library/svelte";
import ImportIssues from "./ImportIssues.svelte";

const warnings = (n: number) =>
  Array.from({ length: n }, (_, i) => ({
    line: 0,
    message: `Warning ${i + 1}`,
  }));

describe("ImportIssues", () => {
  it("shows nothing when there is no issue", () => {
    const { container } = render(ImportIssues, {
      props: { kind: "warning", issues: [] },
    });
    expect(container.querySelector("section")).toBeNull();
  });

  it("lists every issue, with no button, when they all fit", () => {
    render(ImportIssues, { props: { kind: "warning", issues: warnings(3) } });
    expect(screen.getByRole("heading", { name: "Warnings (3)" })).toBeTruthy();
    expect(screen.getAllByRole("listitem")).toHaveLength(3);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it('shows the rest on request instead of losing them behind "...and N more" (#2122)', async () => {
    render(ImportIssues, {
      props: { kind: "warning", issues: warnings(17), shown: 5 },
    });
    expect(screen.getAllByRole("listitem")).toHaveLength(5);
    expect(screen.queryByText(/more/)).toBeNull();

    const button = screen.getByRole("button", { name: "Show all 17 warnings" });
    expect(button.getAttribute("aria-expanded")).toBe("false");
    await fireEvent.click(button);
    const items = screen.getAllByRole("listitem");
    expect(items).toHaveLength(17);
    expect(items[16].textContent).toContain("Warning 17");
    expect(button.getAttribute("aria-expanded")).toBe("true");

    await fireEvent.click(
      screen.getByRole("button", { name: "Show the first 5 only" }),
    );
    expect(screen.getAllByRole("listitem")).toHaveLength(5);
  });

  it("shows a line number and record only when the server sent them", () => {
    render(ImportIssues, {
      props: {
        kind: "error",
        issues: [
          { line: 0, message: "Failed to import family @F1@: boom" },
          { line: 12, record: "@I3@", message: "Bad date" },
        ],
      },
    });
    const list = screen.getByRole("list");
    const [first, second] = within(list).getAllByRole("listitem");
    expect(first.textContent).toBe("Failed to import family @F1@: boom");
    expect(second.textContent).toBe("Line 12: Bad date (@I3@)");
    expect(screen.getByRole("heading", { name: "Errors (2)" })).toBeTruthy();
  });

  it("names one issue in the singular", () => {
    render(ImportIssues, {
      props: {
        kind: "error",
        issues: [
          { line: 0, message: "a" },
          { line: 0, message: "b" },
        ],
        shown: 1,
      },
    });
    expect(
      screen.getByRole("button", { name: "Show all 2 errors" }),
    ).toBeTruthy();
  });
});
