import assert from "node:assert/strict";
import test from "node:test";
import { readOwnedBookingStatus, readOwnedOrderStatus, readOwnedOrderForBooking } from "./mobile-booking-client.ts";

const data = {
  booking_id: "booking-1", hold_id: "hold-1", state: "CONFIRMED",
  hold_expires_at: "2026-10-12T10:00:00Z",
  starts_at: "2026-10-15T10:00:00Z", ends_at: "2026-10-15T11:00:00Z",
};
const request = (payload: unknown, status = 200) => async () => ({
  status, async json() { return payload; },
});

test("native booking resume reads canonical owner and does not guess payment", async () => {
  const actual = await readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request(data));
  assert.equal(actual.state, "CONFIRMED");
  let forwardedCookie = "";
  await readOwnedBookingStatus(
    {baseURL: "https://apgic.ru", sessionCookie: "__Host-apgic_session=trusted"},
    "booking-1",
    async (_url, options) => {
      forwardedCookie = options?.headers?.Cookie ?? "";
      return {status: 200, async json() { return data; }};
    },
  );
  assert.equal(forwardedCookie, "__Host-apgic_session=trusted");
  await assert.rejects(
    readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request({...data, booking_id: "foreign"})),
    /BOOKING_STATUS_INVALID/,
  );
  await assert.rejects(
    readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request({...data, state: "UNVERIFIED"})),
    /BOOKING_STATUS_INVALID/,
  );
});

test("native booking resume fails closed when session, owner or server is unavailable", async () => {
  for (const [status, expected] of [
    [401, /BOOKING_SESSION_REQUIRED/], [403, /BOOKING_SESSION_REQUIRED/],
    [404, /BOOKING_NOT_FOUND/], [503, /BOOKING_OWNER_UNAVAILABLE/],
  ] as const) {
    await assert.rejects(readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request({}, status)), expected);
  }
  await assert.rejects(readOwnedBookingStatus({baseURL: "http://evil.example"}, "booking-1", request(data)), /BOOKING_ORIGIN_INVALID/);
  await assert.rejects(readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "../foreign", request(data)), /BOOKING_ID_INVALID/);
  await assert.rejects(readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request({...data, state:"COMPLETED", starts_at: undefined})), /BOOKING_STATUS_INVALID/);
});

const order = {
  order_id: "order-1", booking_id: "booking-1",
  booking_state: "PENDING_PAYMENT", payment_state: "PENDING_PROVIDER",
  amount_minor: 120000, currency: "RUB", provider_id: "bank-a",
  payment_method: "SBP",
};

test("native order resume reads verified payment evidence, never infers capture from booking", async () => {
  let observedURL = "";
  let observedCookie = "";
  const pending = await readOwnedOrderStatus(
    {baseURL: "https://apgic.ru", sessionCookie: "__Host-apgic_session=trusted"},
    "order-1",
    async (url, init) => {
      observedURL = url;
      observedCookie = init?.headers?.Cookie ?? "";
      assert.equal(init?.cache, "no-store");
      return {status: 200, async json() { return order; }};
    },
  );
  assert.equal(observedURL, "https://apgic.ru/v1/orders/order-1");
  assert.equal(observedCookie, "__Host-apgic_session=trusted");
  assert.equal(pending.payment_state, "PENDING_PROVIDER");
  const captured = {...order, booking_state: "CONFIRMED", payment_state: "CAPTURED"};
  assert.equal(
    (await readOwnedOrderStatus({baseURL: "https://apgic.ru"}, "order-1", request(captured))).payment_state,
    "CAPTURED",
  );
  const refunded = {...captured, booking_state: "CANCELLED", refund_state: "SUCCEEDED"};
  assert.equal(
    (await readOwnedOrderStatus({baseURL: "https://apgic.ru"}, "order-1", request(refunded))).refund_state,
    "SUCCEEDED",
  );
});

test("native order resume denies forged outcomes, foreign orders, unsafe origin, and outages", async () => {
  for (const bad of [
    {...order, order_id: "foreign"},
    {...order, payment_state: "CAPTURED"},
    {...order, refund_state: "SUCCEEDED"},
    {...order, amount_minor: -1},
    {...order, currency: "rub"},
    {...order, payment_method: ""},
    {...order, booking_state: "DENIED"},
    {...order, provider_id: ""},
    {...order, refund_state: "FREE"},
  ]) {
    await assert.rejects(
      readOwnedOrderStatus({baseURL: "https://apgic.ru"}, "order-1", request(bad)),
      /ORDER_STATUS_INVALID/,
    );
  }
  for (const [status, code] of [
    [401, /ORDER_SESSION_REQUIRED/], [403, /ORDER_SESSION_REQUIRED/],
    [404, /ORDER_NOT_FOUND/], [503, /ORDER_OWNER_UNAVAILABLE/],
  ] as const) {
    await assert.rejects(readOwnedOrderStatus({baseURL: "https://apgic.ru"}, "order-1", request({}, status)), code);
  }
  await assert.rejects(readOwnedOrderStatus({baseURL: "http://attacker.example"}, "order-1", request(order)), /ORDER_ORIGIN_INVALID/);
  await assert.rejects(readOwnedOrderStatus({baseURL: "https://apgic.ru"}, "../foreign", request(order)), /ORDER_ID_INVALID/);
});

test("native booking deep-link recovers order after process restart and rejects foreign evidence", async () => {
  let requested = "";
  const own = await readOwnedOrderForBooking(
    {baseURL: "https://apgic.ru"},
    "booking-1",
    async (url, init) => {
      requested = url;
      assert.equal(init?.cache, "no-store");
      return {status: 200, async json() { return order; }};
    },
  );
  assert.equal(requested, "https://apgic.ru/v1/bookings/booking-1/order");
  assert.equal(own.order_id, "order-1");
  await assert.rejects(
    readOwnedOrderForBooking({baseURL: "https://apgic.ru"}, "booking-1", request({...order, booking_id: "foreign"})),
    /ORDER_STATUS_INVALID/,
  );
  await assert.rejects(
    readOwnedOrderForBooking({baseURL: "https://apgic.ru"}, "booking-1", request({}, 404)),
    /ORDER_NOT_FOUND/,
  );
  await assert.rejects(
    readOwnedOrderForBooking({baseURL: "https://apgic.ru"}, "booking-1", request({}, 503)),
    /ORDER_OWNER_UNAVAILABLE/,
  );
});

test("shared appointment projection rejects reversed dates and a blank order identity", async () => {
  await assert.rejects(readOwnedBookingStatus({baseURL: "https://apgic.ru"}, "booking-1", request({
    ...data, ends_at: "2026-10-15T09:00:00Z",
  })), /BOOKING_STATUS_INVALID/);
  await assert.rejects(readOwnedOrderForBooking({baseURL: "https://apgic.ru"}, "booking-1", request({
    ...order, order_id: " ",
  })), /ORDER_STATUS_INVALID/);
});

test("native waitlist transfer confirms the same paid consultation through owner readback", async () => {
  const {confirmWaitlistTransfer}=await import("./mobile-booking-client.ts");
  const booking="123e4567-e89b-42d3-a456-426614174001", wait="123e4567-e89b-42d3-a456-426614174002", slot="123e4567-e89b-42d3-a456-426614174003-slot-20261014T1000Z";
  const before={...data, booking_id:booking};
  const moved={...before,hold_id:"new-hold",starts_at:"2026-10-14T10:00:00Z",ends_at:"2026-10-14T11:00:00Z"};
  const paid={...order,booking_id:booking,booking_state:"CONFIRMED",payment_state:"CAPTURED"};
  for(const mode of ["success","foreign-before","unpaid","foreign-response","wrong-time","changed-order","changed-amount","refund","denied","stale-before","stale-after"]){
    let step=0,live=true,mutations=0;
    const call=async(url:string,init?:RequestInit)=>{
      step++;
      assert.equal(new URL(url).origin,"https://apgic.ru");
      assert.equal(new Headers(init?.headers).get("cookie"),"fixture-session");
      assert.equal(init?.cache,"no-store");
      let value:unknown, status=200;
      if(step===1)value=mode==="foreign-before"?{...before,booking_id:"foreign"}:before;
      else if(step===2){value=mode==="unpaid"?order:paid;if(mode==="stale-before")live=false;}
      else if(step===3){mutations++;assert.equal(init?.method,"POST");assert.equal(new URL(url).pathname,"/v1/client/waitlist/"+wait+"/reschedule");assert.deepEqual(JSON.parse(String(init?.body)),{slot_id:slot});
        value=mode==="foreign-response"?{...moved,booking_id:"foreign"}:moved;
        if(mode==="denied")status=403;
        if(mode==="stale-after")live=false;
      }else if(step===4)value=mode==="wrong-time"?before:moved;
      else if(step===5)value=mode==="changed-order"?{...paid,order_id:"replacement"}:mode==="changed-amount"?{...paid,amount_minor:paid.amount_minor+1}:mode==="refund"?{...paid,refund_state:"REQUESTED"}:paid;
      else throw new Error("unexpected request");
      return {status,json:async()=>value};
    };
    const effect=confirmWaitlistTransfer({baseURL:"https://apgic.ru",sessionCookie:"fixture-session"},wait,slot,booking,moved.starts_at,call,()=>live);
    if(mode==="success"){assert.deepEqual(await effect,moved);assert.equal(step,5);}
    else await assert.rejects(effect,mode==="denied"?/BOOKING_SESSION_REQUIRED/:/INVALID|UNAVAILABLE|UNCONFIRMED|CONTEXT_CHANGED/);
    assert.equal(mutations,["foreign-before","unpaid","stale-before"].includes(mode)?0:1,mode);
  }
});
