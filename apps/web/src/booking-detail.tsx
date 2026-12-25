"use client";

import { useEffect, useState } from "react";
import ConsultationResultView from "./consultation-result";
import ConsultationJourney from "./consultation-journey";
import ConsultationHistory from "./consultation-history";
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

  useEffect(() => {
    let active = true;
    const controller = new AbortController();
    setStatus("CHECKING");
    setView(null);
    setOrder(null);
    setOrderStatus("CHECKING");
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
    };
  }, [bookingID, retry]);

  const booking = view?.id === bookingID ? view.booking : null;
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
      <button type="button" onClick={() => setRetry((value) => value + 1)}
        disabled={status === "CHECKING"}>Проверить актуальный статус</button>
      <p><a href="/">Вернуться на главную</a></p>
    </main>
  );
}

function BookingServiceReport({bookingID}:{bookingID:string}) {
  const [kind,setKind]=useState("COMPLAINT");
  const [busy,setBusy]=useState(false);
  const [message,setMessage]=useState("");
  async function submit(){
    if(busy)return;
    setBusy(true);setMessage("");
    try{
      const response=await fetch("/v1/booking-service-reports",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json"},body:JSON.stringify({booking_id:bookingID,kind})});
      if(!response.ok)throw new Error("Не удалось зарегистрировать обращение.");
      const result=await response.json();
      if(result.state!=="RECEIVED"||!result.id)throw new Error("Регистрация не подтверждена.");
      setMessage("Обращение зарегистрировано: "+result.id);
    }catch{setMessage("Регистрация не подтверждена. Можно повторить запрос.");}
    finally{setBusy(false);}
  }
  return <section aria-label="Обращение по записи"><h3>Сообщить о проблеме</h3>
    <p>Обращение не является автоматически подтверждённым нарушением. При непосредственной угрозе обращайтесь в местные экстренные службы.</p>
    <label>Тип обращения <select value={kind} onChange={e=>setKind(e.target.value)} disabled={busy}><option value="COMPLAINT">Жалоба на услугу</option><option value="SAFETY_REPORT">Проблема безопасности</option></select></label>
    <button type="button" disabled={busy} onClick={()=>void submit()}>Зарегистрировать обращение</button>
    {message&&<p role="status">{message}</p>}
  </section>;
}
