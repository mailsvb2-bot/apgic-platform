"use client";

import { useEffect, useRef, useState } from "react";
import ConsultationResultView from "./consultation-result";
import ConsultationJourney from "./consultation-journey";
import ConsultationHistory from "./consultation-history";
import BookingServiceReport from "./booking-service-report";
import ReservationWithdrawalPanel from "./reservation-withdrawal";
import {isResumableConsultationOrder} from "../../../packages/contracts/src/consultation-checkout-resume";
import {BookingCalendarExportLink} from "./booking-calendar-export";

import type { BookingStatus, OrderStatus } from "../../../packages/contracts/src/generated/apgic-v1";
import {requireOwnedBookingStatus, requireOwnedOrderForBooking} from "../../../packages/contracts/src/booking-status";

type BookingState = BookingStatus["state"];

const labels: Record<BookingState, string> = {
  HELD: "Время временно удерживается",
  PENDING_PAYMENT: "Ожидается подтверждение оплаты внешним провайдером",
  CONFIRMED: "Запись подтверждена",
  CANCELLED: "Запись отменена",
  EXPIRED: "Срок удержания времени истёк",
  COMPLETED: "Запись завершена",
  NO_SHOW: "Неявка",
};

export default function BookingDetail({ bookingID }: { bookingID: string }) {
  const [retry, setRetry] = useState(0);
  const [view, setView] = useState<{ id: string; booking: BookingStatus } | null>(null);
  const [status, setStatus] = useState<"CHECKING" | "READY" | "DENIED" | "NOT_FOUND" | "UNAVAILABLE">("CHECKING");
  const [order, setOrder] = useState<OrderStatus | null>(null);
  const [orderStatus, setOrderStatus] = useState<"CHECKING" | "VERIFIED" | "NO_CHECKOUT" | "UNAVAILABLE">("CHECKING");
  const [retainedJourney, setRetainedJourney] = useState(false);
  const [revalidating, setRevalidating] = useState(false);
  const [withdrawing, setWithdrawing] = useState(false);
  const [withdrawalUnknown, setWithdrawalUnknown] = useState(false);
  const lifecycle = useRef<{ refresh: () => void; startWithdrawal: () => ((unresolved:boolean) => void) | null } | null>(null);

  useEffect(() => {
    let active = true;
    let lastBookingState: BookingState | null = null;
    let withdrawalPending = false, withdrawalUnresolved = false, refreshPending = false;
    let reading = false, foregroundQueued = false;
    const controller = new AbortController();
    const clear = () => {
      setStatus("CHECKING"); setView(null); setOrder(null); setOrderStatus("CHECKING"); setRetainedJourney(false); setRevalidating(false); setWithdrawing(false); setWithdrawalUnknown(false);
    };
    const refresh = (sessionChanged = false) => {
      if (!active) return;
      if ((withdrawalPending || withdrawalUnresolved) && !sessionChanged) { refreshPending = true; return; }
      // Invalidate the current reads synchronously, before React's next effect.
      active = false; controller.abort(); clear(); setRetry(value => value + 1);
    };
    const currentLifecycle = {
      refresh: () => refresh(),
      startWithdrawal: () => {
        if (!active || withdrawalPending) return null;
        withdrawalPending = true; setWithdrawing(true); setWithdrawalUnknown(false);
        return (unresolved: boolean) => {
          if (!active) return;
          withdrawalPending = false; withdrawalUnresolved = unresolved;
          setWithdrawing(false); setWithdrawalUnknown(unresolved);
          // Do not unmount the exact readback owner while its receipt is unknown.
          if (refreshPending && !unresolved) refresh();
        };
      },
    };
    lifecycle.current = currentLifecycle;
    const foreground = () => {
      if (!active || document.visibilityState !== "visible" || !lastBookingState) return;
      if (withdrawalPending || withdrawalUnresolved) { refreshPending = true; return; }
      if (lastBookingState === "HELD" || lastBookingState === "PENDING_PAYMENT") {
        refresh(); return;
      }
      // A room popup can change window focus. Reconcile this exact booking
      // and its economic projection in place, rather than remounting an
      // unchanged consultation (or leaving a now-terminal booking stale).
      if (reading) { foregroundQueued = true; return; }
      void readDetails(true);
    };
    const pageshow = (event: PageTransitionEvent) => { if (event.persisted) foreground(); };
    const session = () => refresh(true);
    window.addEventListener("focus", foreground);
    document.addEventListener("visibilitychange", foreground);
    window.addEventListener("pageshow", pageshow);
    window.addEventListener("apgic:client-session-established", session);
    const acceptsRead = () => {
      if (!active) return false;
      if (withdrawalPending || withdrawalUnresolved) { refreshPending = true; return false; }
      return true;
    };
    async function readDetails(soft = false) {
      reading = true;
      if (soft) setRevalidating(true);
      const readController = new AbortController();
      const abortRead = () => readController.abort();
      controller.signal.addEventListener("abort", abortRead, {once:true});
      const deadline = setTimeout(abortRead, 10000);
      try {
        const response = await fetch(`/v1/bookings/${encodeURIComponent(bookingID)}`, {
          method: "GET",
          credentials: "include",
          cache: "no-store",
          headers: { Accept: "application/json" },
          signal: readController.signal,
        });
        if (!acceptsRead()) return;
        if (response.status === 401 || response.status === 403) {
          setView(null); setOrder(null); setRetainedJourney(false); setStatus("DENIED");
          return;
        }
        if (response.status === 404) {
          setView(null); setOrder(null); setRetainedJourney(false); setStatus("NOT_FOUND");
          return;
        }
        if (!response.ok) {
          setStatus("UNAVAILABLE");
          return;
        }
        const payload = requireOwnedBookingStatus(await response.json(), bookingID);
        if (!acceptsRead()) return;
        const changed = lastBookingState !== payload.state;
        lastBookingState = payload.state;
        // A newly verified terminal booking must immediately replace a stale
        // confirmed view; never pair it with the older payment projection.
        // If the booking is unchanged, retain its mounted journey while the
        // same exact order is checked, then commit both readbacks together.
        if (!soft || changed) {
          setOrder(null); setOrderStatus("CHECKING");
          setView({ id: bookingID, booking: payload }); setStatus("READY");
        }
        const showBooking = () => { setView({ id: bookingID, booking: payload }); setStatus("READY"); };
        try {
          const financial = await fetch(`/v1/bookings/${encodeURIComponent(bookingID)}/order`, {
            method: "GET", credentials: "include", cache: "no-store",
            headers: { Accept: "application/json" }, signal: readController.signal,
          });
          if (!acceptsRead()) return;
          if (financial.status === 401 || financial.status === 403) {
            setView(null); setOrder(null); setRetainedJourney(false); setStatus("DENIED");
            return;
          }
          if (financial.status === 404) {
            showBooking(); setOrder(null); setRetainedJourney(false); setOrderStatus("NO_CHECKOUT"); return;
          }
          if (!financial.ok) {
            showBooking(); setOrder(null); setOrderStatus("UNAVAILABLE"); return;
          }
          const economic = requireOwnedOrderForBooking(await financial.json(), bookingID);
          if (!acceptsRead()) return;
          showBooking();
          if (economic.booking_state !== payload.state) {
            setOrder(null); setOrderStatus("UNAVAILABLE"); return;
          }
          setOrder(economic); setOrderStatus("VERIFIED");
          setRetainedJourney(payload.state === "CONFIRMED" && economic.payment_state === "CAPTURED" && !economic.refund_state);
        } catch {
          if (acceptsRead()) { showBooking(); setOrder(null); setOrderStatus("UNAVAILABLE"); }
        }
      } catch {
        if (acceptsRead()) setStatus("UNAVAILABLE");
      } finally {
        clearTimeout(deadline); controller.signal.removeEventListener("abort", abortRead);
        reading = false;
        if (active && soft) setRevalidating(false);
        if (foregroundQueued && active) {
          foregroundQueued = false;
          foreground();
        }
      }
    }
    clear();
    void readDetails();
    return () => {
      active = false;
      controller.abort();
      if (lifecycle.current === currentLifecycle) lifecycle.current = null;
      window.removeEventListener("focus", foreground);
      document.removeEventListener("visibilitychange", foreground);
      window.removeEventListener("pageshow", pageshow);
      window.removeEventListener("apgic:client-session-established", session);
    };
  }, [bookingID, retry]);

  const booking = view?.id === bookingID ? view.booking : null;
  const visibleLifecycle = lifecycle.current;
  const paidEntitlement = orderStatus === "VERIFIED" &&
    order?.payment_state === "CAPTURED" &&
    !order.refund_state &&
    booking?.booking_id === order?.booking_id &&
    booking?.state === order?.booking_state;
  return (
    <main>
      <h1>Моя запись</h1>
      <p>Актуальное состояние запрашивается у APGIC. Данные этой страницы не подтверждают оплату сами по себе.</p>
      {status === "CHECKING" ? <p role="status">Проверяем запись на сервере…</p> : null}
      {status === "DENIED" ? <p role="alert">Для просмотра своей записи необходимо войти в аккаунт.</p> : null}
      {status === "NOT_FOUND" ? <p role="alert">Запись не найдена или не принадлежит вашему аккаунту.</p> : null}
      {status === "UNAVAILABLE" ? <p role="alert">Не удалось проверить запись на сервере. Состояние не подтверждено.</p> : null}
      {status === "READY" && booking ? (
        <section aria-label="Подтверждённое состояние записи">
          <h2>{labels[booking.state]}</h2>
          {revalidating ? <p role="status">Уточняем актуальное состояние записи и платежа…</p> : null}
          <p>Идентификатор записи: {booking.booking_id}</p>
          {orderStatus === "CHECKING" ? <p role="status">Проверяем платёж у внешнего исполнителя…</p> : null}
          {orderStatus === "UNAVAILABLE" ? <p role="alert">Платёжные сведения не удалось проверить. Не считайте запись оплаченной только по её статусу.</p> : null}
          {orderStatus === "NO_CHECKOUT" ? <p role="status">Заказ на оплату ещё не создан либо недоступен. Подтверждения списания нет.</p> : null}
          {orderStatus === "VERIFIED" && order ? (
            <section aria-label="Подтверждённые сведения о платеже">
              <h3>Состояние оплаты</h3>
              <p>Заказ: {order.order_id}</p>
              <p>{order.payment_state === "CAPTURED" ? "Списание подтверждено провайдером." : "Подтверждение оплаты от провайдера пока не получено."}</p>
              {order.refund_state ? <p>Возврат через провайдера: {order.refund_state}.</p> : null}
            </section>
          ) : null}
          {booking.starts_at ? <p>Начало: {new Date(booking.starts_at).toLocaleString("ru-RU")}.</p> : null}
          {booking.ends_at ? <p>Окончание: {new Date(booking.ends_at).toLocaleString("ru-RU")}.</p> : null}
          {booking.state==="CONFIRMED"&&booking.ends_at&&Date.parse(booking.ends_at)>Date.now()?<p><BookingCalendarExportLink bookingID={bookingID}/></p>:null}
          {["HELD","PENDING_PAYMENT","CONFIRMED"].includes(booking.state)&&<ReservationWithdrawalPanel holdID={booking.hold_id} disabled={withdrawing} onMutationStart={()=>visibleLifecycle?.startWithdrawal()??null} onChanged={()=>visibleLifecycle?.refresh()}/>}
          {orderStatus==="VERIFIED"&&isResumableConsultationOrder({id:booking.hold_id,booking_id:booking.booking_id,booking_state:booking.state,expires_at:booking.hold_expires_at},order)?<p><a href={"/?resume_hold="+encodeURIComponent(booking.hold_id)}>Проверить и продолжить ранее начатую оплату</a></p>:null}
          {booking.state === "HELD" || booking.state === "PENDING_PAYMENT" ?
            <p>Это ещё не подтверждённая консультация. Не совершайте повторную оплату без проверки заказа.</p> : null}
          {(booking.state === "CONFIRMED" || booking.state === "COMPLETED") ? (
            <>
              {/* Historical outcome is a separate owner-authorized read.
                  An absent/uncertain payment must block a NEW media grant,
                  never erase or conceal an existing provider-confirmed result. During an
                  unavailable payment read, keep the already mounted presentation
                  but hide new room actions. Canonical join still authorizes each use. */}
              {paidEntitlement || booking.state==="COMPLETED" || (retainedJourney && booking.state==="CONFIRMED" && orderStatus==="UNAVAILABLE") ? <ConsultationJourney key={bookingID + "-journey"} bookingID={bookingID} reviewOnly={booking.state==="COMPLETED"} roomActionsAllowed={paidEntitlement} /> : null}
              <ConsultationResultView key={bookingID} bookingID={bookingID} />
              {!paidEntitlement ? (
                <p role="status">Вход в защищённую медиакомнату недоступен без подтверждённого права доступа и платежа. Историю проведённой консультации можно проверить отдельно; её достоверность подтверждает сервер.</p>
              ) : null}
            </>
          ) : null}
          {["CONFIRMED", "COMPLETED", "CANCELLED", "NO_SHOW"].includes(booking.state) ?
            <><ConsultationHistory key={bookingID + "-history"} bookingID={bookingID} /><BookingServiceReport key={bookingID + "-report"} bookingID={bookingID}/></> : null}
        </section>
      ) : null}
      <button type="button" onClick={() => visibleLifecycle?.refresh()}
        disabled={status === "CHECKING" || withdrawing || withdrawalUnknown}>Проверить актуальный статус</button>
      <p><a href="/">Вернуться на главную</a></p>
    </main>
  );
}
