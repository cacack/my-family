import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "@testing-library/svelte";
import RestorePointBrowser from "./RestorePointBrowser.svelte";
import * as apiModule from "#lib/api/client.js";

vi.mock("#lib/api/client.js", async (importOriginal) => {
  const actual = await importOriginal<typeof apiModule>();
  return { ...actual, api: { getPersonRestorePoints: vi.fn(), getMediaRestorePoints: vi.fn() } };
});

describe("RestorePointBrowser", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("shows a person merge as its own action, named by who was merged in (#1487)", async () => {
    vi.mocked(apiModule.api.getPersonRestorePoints).mockResolvedValue({
      items: [
        {
          version: 3,
          timestamp: "2026-01-17T10:30:00Z",
          action: "updated",
          summary: "marked as a brick wall",
          is_restorable: false,
        },
        {
          version: 2,
          timestamp: "2026-01-16T10:30:00Z",
          action: "merged",
          summary: "merged with Jane Doe",
          is_restorable: true,
        },
      ],
      total: 2,
      has_more: false,
    });
    const onSelectVersion = vi.fn();

    render(RestorePointBrowser, {
      entityType: "person",
      entityId: "11111111-1111-1111-1111-111111111111",
      currentVersion: 3,
      onSelectVersion,
    });

    expect((await screen.findByText("merged")).className).toContain("bg-purple-100");
    expect(screen.getByText("merged with Jane Doe")).toBeDefined();
    await fireEvent.click(screen.getByRole("button", { name: "Restore to this version" }));
    expect(onSelectVersion).toHaveBeenCalledWith(2, "merged with Jane Doe");
  });

  it("offers no restore to a delete that a restore has undone (#1613)", async () => {
    const point = { timestamp: "2026-01-17T10:30:00Z", is_restorable: false };
    vi.mocked(apiModule.api.getPersonRestorePoints).mockResolvedValue({
      items: [
        { ...point, version: 3, action: "restored", summary: "restored" },
        { ...point, version: 2, action: "deleted", summary: "deleted" },
        { ...point, version: 1, action: "created", summary: "created", is_restorable: true },
      ],
      total: 3,
      has_more: false,
    });
    const onSelectVersion = vi.fn();

    render(RestorePointBrowser, {
      entityType: "person",
      entityId: "11111111-1111-1111-1111-111111111111",
      currentVersion: 3,
      onSelectVersion,
    });

    const [badge] = await screen.findAllByText("restored");
    expect(badge.className).toContain("bg-green-100");
    await fireEvent.click(screen.getByRole("button", { name: "Restore to this version" }));
    expect(onSelectVersion).toHaveBeenCalledWith(1, "created");
  });

  it("says why a deleted media item cannot be restored (#2081)", async () => {
    const point = { timestamp: "2026-01-17T10:30:00Z", is_restorable: false };
    vi.mocked(apiModule.api.getMediaRestorePoints).mockResolvedValue({
      items: [
        { ...point, version: 2, action: "deleted", summary: "deleted" },
        { ...point, version: 1, action: "created", summary: "created" },
      ],
      total: 2,
      has_more: false,
    });

    render(RestorePointBrowser, {
      entityType: "media",
      entityId: "11111111-1111-1111-1111-111111111111",
      onSelectVersion: vi.fn(),
    });

    expect(await screen.findByText(/This media item cannot be restored/)).toBeDefined();
    expect(screen.getByText("Current")).toBeDefined();
    expect(screen.queryByRole("button", { name: "Restore to this version" })).toBeNull();
  });
});
