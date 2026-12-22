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
