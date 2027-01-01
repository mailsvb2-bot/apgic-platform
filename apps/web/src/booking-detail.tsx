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
  const [withdrawing, setWithdrawing] = useState(false);
  const [withdrawalUnknown, setWithdrawalUnknown] = useState(false);
  const lifecycle = useRef<{ refresh: () => void; startWithdrawal: () => ((unresolved:boolean) => void) | null } | null>(null);

  useEffect(() => {
    let active = true;
    let lastBookingState: BookingState | null = null;
    let withdrawalPending = false, withdrawalUnresolved = false, refreshPending = false;
    const controller = new AbortController();
    const clear = () => {
      setStatus("CHECKING"); setView(null); setOrder(null); setOrderStatus("CHECKING"); setWithdrawing(false); setWithdrawalUnknown(false);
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
      // Only prepayment appointments are rechecked on return to a tab. Do not
      // remount the active consultation journey merely because a room popup
      // changes window focus. Its media/readiness owner revalidates separately.
      if (document.visibilityState === "visible" && (lastBookingState === "HELD" || lastBookingState === "PENDING_PAYMENT")) refresh();
    };
    const pageshow = (event: PageTransitionEvent) => { if (event.persisted) foreground(); };
    const session = () => refresh(true);
    window.addEventListener("focus", foreground);
    document.addEventListener("visibilitychange", foreground);
    window.addEventListener("pageshow", pageshow);
    window.addEventListener("apgic:client-session-established", session);
    clear();
    void (async () => {
      try {
        const response = await fetch(`/v1/bookings/${encodeURIComponent(bookingID)}`, {
          method: "GET",
          credentials: "include",
          cache: "no-store",
          headers: { Accept: "application/json" },
          signal: controller.signal,
        });
        if (!active) return;
        if (response.status === 401 || response.status === 403) {
          setStatus("DENIED");
          return;
        }
        if (response.status === 404) {
          setStatus("NOT_FOUND");
          return;
        }
        if (!response.ok) {
          setStatus("UNAVAILABLE");
          return;
        }
        const payload = requireOwnedBookingStatus(await response.json(), bookingID);
        if (!active) return;
        lastBookingState = payload.state;
        // A verified appointment is independently useful even when the external
        // payment projection is slow or unavailable. Never block its history
        // on that read; a new room grant still requires verified order evidence.
        setView({ id: bookingID, booking: payload });
        setStatus("READY");
        try {
          const financial = await fetch(`/v1/bookings/${encodeURIComponent(bookingID)}/order`, {
            method: "GET", credentials: "include", cache: "no-store",
            headers: { Accept: "application/json" }, signal: controller.signal,
          });
          if (!active) return;
          if (financial.status === 401 || financial.status === 403) {
            setView(null); setOrder(null); setStatus("DENIED");
            return;
          }
          if (financial.status === 404) {
            setOrderStatus("NO_CHECKOUT"); return;
          }
          if (!financial.ok) {
            setOrderStatus("UNAVAILABLE"); return;
          }
          const economic = requireOwnedOrderForBooking(await financial.json(), bookingID);
          if (!active) return;
          if (economic.booking_state !== payload.state) {
            setOrderStatus("UNAVAILABLE"); return;
          }
          setOrder(economic); setOrderStatus("VERIFIED");
        } catch {
          if (active) setOrderStatus("UNAVAILABLE");
        }
      } catch {
        if (active) setStatus("UNAVAILABLE");
      }
    })();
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
                  never erase or conceal an existing provider-confirmed result. */}
              {paidEntitlement||booking.state==="COMPLETED" ? <ConsultationJourney key={bookingID + "-journey"} bookingID={bookingID} reviewOnly={booking.state==="COMPLETED"} /> : null}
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
