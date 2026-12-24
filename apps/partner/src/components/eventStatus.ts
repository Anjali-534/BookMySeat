import type { EventStatus } from "@bookmyseat/types";

export const EVENT_STATUS: Record<EventStatus, { label: string; cls: string }> = {
  draft: { label: "Draft", cls: "bg-bg text-muted" },
  pending_review: { label: "In review", cls: "bg-warning/10 text-warning" },
  published: { label: "Live", cls: "bg-success/10 text-success" },
  rejected: { label: "Not approved", cls: "bg-danger/10 text-danger" },
  cancelled: { label: "Cancelled", cls: "bg-bg text-muted" },
};
