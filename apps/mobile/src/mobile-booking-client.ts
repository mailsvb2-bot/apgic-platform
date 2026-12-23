import type { BookingStatus, OrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";
import { requireOwnedBookingStatus, requireOwnedOrderStatus, requireOwnedOrderForBooking } from "../../../packages/contracts/src/booking-status.ts";
export { requireOwnedBookingStatus, requireOwnedOrderStatus } from "../../../packages/contracts/src/booking-status.ts";

type BookingFetch = (url: string, init?: {
  credentials?: "include";
  headers?: Record<string, string>;
  cache?: "no-store";
}) => Promise<{ status: number; json(): Promise<unknown> }>;

export type BookingClientConfig = {
  baseURL: string;
  sessionCookie?: string;
};

// Native and web use one APGIC owner-scoped projection. Never infer confirmed
// booking, entitlement or payment outcome from cached device state.
export async function readOwnedBookingStatus(
  config: BookingClientConfig,
  bookingID: string,
  request: BookingFetch = (url, init) => fetch(url, init),
): Promise<BookingStatus> {
  const {baseURL, sessionCookie} = config;
  if (!bookingID.trim() || bookingID.includes("/") || bookingID.includes("?") || bookingID.includes("#")) {
    throw new Error("BOOKING_ID_INVALID");
  }
  let origin: URL;
  try { origin = new URL(baseURL); } catch { throw new Error("BOOKING_ORIGIN_INVALID"); }
  const local = origin.protocol === "http:" && (origin.hostname === "localhost" || origin.hostname === "127.0.0.1");
  if ((origin.protocol !== "https:" && !local) || origin.username || origin.password ||
      origin.search || origin.hash || (origin.pathname && origin.pathname !== "/")) {
    throw new Error("BOOKING_ORIGIN_INVALID");
  }
  const response = await request(origin.origin + "/v1/bookings/" + encodeURIComponent(bookingID), {
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      ...(sessionCookie ? {Cookie: sessionCookie} : {}),
    },
  });
  if (response.status === 401 || response.status === 403) throw new Error("BOOKING_SESSION_REQUIRED");
  if (response.status === 404) throw new Error("BOOKING_NOT_FOUND");
  if (response.status !== 200) throw new Error("BOOKING_OWNER_UNAVAILABLE");
  return requireOwnedBookingStatus(await response.json(), bookingID);
}

// Refreshes server-owned financial and booking evidence on the same secure
// API origin as native booking recovery. Neither successful refund nor capture
// can be derived from a local booking state.
export async function readOwnedOrderStatus(
  config: BookingClientConfig,
  orderID: string,
  request: BookingFetch = (url, init) => fetch(url, init),
): Promise<OrderStatus> {
  if (!orderID.trim() || orderID.includes("/") || orderID.includes("?") || orderID.includes("#")) {
    throw new Error("ORDER_ID_INVALID");
  }
  const {baseURL, sessionCookie} = config;
  let origin: URL;
  try { origin = new URL(baseURL); } catch { throw new Error("ORDER_ORIGIN_INVALID"); }
  const local = origin.protocol === "http:" && (origin.hostname === "localhost" || origin.hostname === "127.0.0.1");
  if ((origin.protocol !== "https:" && !local) || origin.username || origin.password ||
      origin.search || origin.hash || (origin.pathname && origin.pathname !== "/")) {
    throw new Error("ORDER_ORIGIN_INVALID");
  }
  const response = await request(origin.origin + "/v1/orders/" + encodeURIComponent(orderID), {
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      ...(sessionCookie ? {Cookie: sessionCookie} : {}),
    },
  });
  if (response.status === 401 || response.status === 403) throw new Error("ORDER_SESSION_REQUIRED");
  if (response.status === 404) throw new Error("ORDER_NOT_FOUND");
  if (response.status !== 200) throw new Error("ORDER_OWNER_UNAVAILABLE");
  return requireOwnedOrderStatus(await response.json(), orderID);
}

/**
 * Deep-linked native booking pages restore the canonical payment without
 * relying on an order ID cached on the device. A missing checkout is a 404,
 * not evidence of a completed, failed or refunded payment.
 */
export async function readOwnedOrderForBooking(
  config: BookingClientConfig,
  bookingID: string,
  request: BookingFetch = (url, init) => fetch(url, init),
): Promise<OrderStatus> {
  if (!bookingID.trim() || bookingID.includes("/") || bookingID.includes("?") || bookingID.includes("#")) {
    throw new Error("BOOKING_ID_INVALID");
  }
  const {baseURL, sessionCookie} = config;
  let origin: URL;
  try { origin = new URL(baseURL); } catch { throw new Error("ORDER_ORIGIN_INVALID"); }
  const local = origin.protocol === "http:" && (origin.hostname === "localhost" || origin.hostname === "127.0.0.1");
  if ((origin.protocol !== "https:" && !local) || origin.username || origin.password ||
      origin.search || origin.hash || (origin.pathname && origin.pathname !== "/")) {
    throw new Error("ORDER_ORIGIN_INVALID");
  }
  const response = await request(origin.origin + "/v1/bookings/" + encodeURIComponent(bookingID) + "/order", {
    credentials: "include",
    cache: "no-store",
    headers: {
      Accept: "application/json",
      ...(sessionCookie ? {Cookie: sessionCookie} : {}),
    },
  });
  if (response.status === 401 || response.status === 403) throw new Error("ORDER_SESSION_REQUIRED");
  if (response.status === 404) throw new Error("ORDER_NOT_FOUND");
  if (response.status !== 200) throw new Error("ORDER_OWNER_UNAVAILABLE");
  return requireOwnedOrderForBooking(await response.json(), bookingID);
}

// Waitlist operations stay on the same owner-scoped booking API. A native
// transfer must not infer success from the request or create another order.
export async function confirmWaitlistTransfer(
  config: BookingClientConfig, waitID: string, slotID: string, bookingID: string, startsAt: string,
  request: (url: string, init?: RequestInit) => Promise<{status: number; json(): Promise<unknown>}> = (url, init) => fetch(url, init),
  current: () => boolean = () => true,
): Promise<BookingStatus> {
  const uuid = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
  // Live slots expose the canonical public reference, not the database UUID.
  const slot = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}-slot-\d{8}T\d{4}Z$/i;
  if (![waitID, bookingID].every(id => uuid.test(id)) || !slot.test(slotID) || !Number.isFinite(Date.parse(startsAt))) {
    throw new Error("WAITLIST_TRANSFER_INVALID");
  }
  // Existing booking and order authority is re-read, never supplied by a
  // stale UI card. The parent booking owner keeps the original paid order.
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  const before = await readOwnedBookingStatus(config, bookingID, request);
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  const oldOrder = await readOwnedOrderForBooking(config, bookingID, request);
  if (before.state !== "CONFIRMED" || oldOrder.booking_state !== "CONFIRMED" ||
      oldOrder.payment_state !== "CAPTURED" || oldOrder.refund_state ||
      Date.parse(startsAt) > Date.parse(before.starts_at!)) {
    throw new Error("WAITLIST_TRANSFER_UNAVAILABLE");
  }
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  const response = await request(new URL("/v1/client/waitlist/" + encodeURIComponent(waitID) + "/reschedule", config.baseURL).toString(), {
    method: "POST", credentials: "include", cache: "no-store",
    headers: {"Content-Type": "application/json", ...(config.sessionCookie ? {Cookie: config.sessionCookie} : {})},
    body: JSON.stringify({slot_id: slotID}),
  });
  if (response.status === 401 || response.status === 403) throw new Error("BOOKING_SESSION_REQUIRED");
  if (response.status !== 200) throw new Error("WAITLIST_TRANSFER_UNCONFIRMED");
  const changed = requireOwnedBookingStatus(await response.json(), bookingID);
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  const fresh = await readOwnedBookingStatus(config, bookingID, request);
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  const order = await readOwnedOrderForBooking(config, bookingID, request);
  if (!current()) throw new Error("WAITLIST_TRANSFER_CONTEXT_CHANGED");
  if (changed.state !== "CONFIRMED" || fresh.state !== "CONFIRMED" ||
      Date.parse(changed.starts_at!) !== Date.parse(startsAt) ||
      Date.parse(fresh.starts_at!) !== Date.parse(startsAt) ||
      Date.parse(fresh.ends_at!) !== Date.parse(changed.ends_at!) ||
      fresh.hold_id !== changed.hold_id || order.order_id !== oldOrder.order_id ||
      order.amount_minor !== oldOrder.amount_minor || order.currency !== oldOrder.currency ||
      order.provider_id !== oldOrder.provider_id || order.payment_method !== oldOrder.payment_method ||
      order.booking_state !== "CONFIRMED" || order.payment_state !== "CAPTURED" || order.refund_state) {
    throw new Error("WAITLIST_TRANSFER_UNCONFIRMED");
  }
  return fresh;
}
