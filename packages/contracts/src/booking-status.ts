import type { BookingStatus, OrderStatus } from "./generated/apgic-v1.ts";

// One read-only owner-scoped booking/order projection validation for web and native.
// A booking remains an appointment, not proof of money movement or a media grant.
const knownStates = new Set<BookingStatus["state"]>([
  "HELD", "PENDING_PAYMENT", "CONFIRMED", "CANCELLED", "EXPIRED", "COMPLETED", "NO_SHOW",
]);

export function requireOwnedBookingStatus(payload: unknown, bookingID: string): BookingStatus {
  if (!payload || typeof payload !== "object") {
    throw new Error("BOOKING_STATUS_INVALID");
  }
  const view = payload as Partial<BookingStatus>;
  if (view.booking_id !== bookingID || !knownStates.has(view.state as BookingStatus["state"]) ||
    typeof view.hold_id !== "string" || !view.hold_id.trim() ||
    typeof view.hold_expires_at !== "string" || !Number.isFinite(Date.parse(view.hold_expires_at)) ||
    (view.starts_at !== undefined && (typeof view.starts_at !== "string" || !Number.isFinite(Date.parse(view.starts_at)))) ||
    (view.ends_at !== undefined && (typeof view.ends_at !== "string" || !Number.isFinite(Date.parse(view.ends_at)))) ||
    (view.starts_at !== undefined && view.ends_at !== undefined && Date.parse(view.ends_at) <= Date.parse(view.starts_at)) ||
    ((view.state === "CONFIRMED" || view.state === "COMPLETED") &&
      (view.starts_at === undefined || view.ends_at === undefined))) {
    throw new Error("BOOKING_STATUS_INVALID");
  }
  return view as BookingStatus;
}

const knownOrderPayments = new Set<OrderStatus["payment_state"]>(["PENDING_PROVIDER", "CAPTURED"]);
const knownAttempts = new Set(["CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
const knownRefunds = new Set<NonNullable<OrderStatus["refund_state"]>>([
  "REQUESTED", "SENT", "PENDING", "SUCCEEDED", "FAILED_TERMINAL", "AMBIGUOUS",
]);

export function requireOwnedOrderStatus(payload: unknown, orderID: string): OrderStatus {
  if (!payload || typeof payload !== "object") {
    throw new Error("ORDER_STATUS_INVALID");
  }
  const value = payload as Partial<OrderStatus>;
  if (typeof orderID !== "string" || !orderID.trim() || value.order_id !== orderID ||
      typeof value.booking_id !== "string" || !value.booking_id.trim() ||
      !knownStates.has(value.booking_state as BookingStatus["state"]) ||
      !knownOrderPayments.has(value.payment_state as OrderStatus["payment_state"]) ||
      typeof value.amount_minor !== "number" || !Number.isSafeInteger(value.amount_minor) ||
      value.amount_minor <= 0 ||
      typeof value.currency !== "string" || !/^[A-Z]{3}$/.test(value.currency) ||
      typeof value.provider_id !== "string" || !value.provider_id.trim() ||
      typeof value.payment_method !== "string" || !value.payment_method.trim() ||
      (value.payment_attempt_state !== undefined && !knownAttempts.has(value.payment_attempt_state)) ||
      (value.refund_state !== undefined && !knownRefunds.has(value.refund_state)) ||
      (value.refund_state !== undefined && value.payment_state !== "CAPTURED") ||
      (value.payment_state === "CAPTURED" &&
       (value.booking_state === "HELD" || value.booking_state === "PENDING_PAYMENT"))) {
    throw new Error("ORDER_STATUS_INVALID");
  }
  return value as OrderStatus;
}

export function requireOwnedOrderForBooking(payload: unknown, bookingID: string): OrderStatus {
  if (!payload || typeof payload !== "object" ||
      (payload as Partial<OrderStatus>).booking_id !== bookingID ||
      typeof (payload as Partial<OrderStatus>).order_id !== "string") {
    throw new Error("ORDER_STATUS_INVALID");
  }
  return requireOwnedOrderStatus(payload, (payload as OrderStatus).order_id);
}
