"use client";

import {useCallback,useEffect,useRef,useState} from "react";
import {
  personalDateTime,personalBookingLabel,personalConsultationLabel,consultationPurchaseSummary,personalProgressLabel,reconcilePersonalPreferences,reconcilePersonalAppointment,reconcilePersonalCheckIn,personalBookingScope,mergeUpcomingPage,mergeUpcomingExact,mergeRequestPage,mergeHistoryPage,
  type ClientPersonalCheckInInput,type ConfirmedPersonalCheckIn,
  type ClientPersonalBooking,type ClientPersonalView,type ClientPersonalPreferences,
} from "../../../packages/contracts/src/client-personal";
import {loadClientPersonal,loadClientUpcoming,loadClientUpcomingBooking,loadClientRequestPage,saveClientPersonalPreferences,recordPersonalCheckIn,PersonalAPIError} from "./client-personal-api";
import ClientDeletionRequest from "./client-deletion-request";
import ClientWaitlist from "./client-waitlist";
import ReservationWithdrawalPanel from "./reservation-withdrawal";
import BookingReschedulePanel from "./booking-reschedule-panel";
import ConsultationPurchaseHistory from "./consultation-purchase-history";
import {AcademyPurchaseHistory} from "./academy-purchases";
import {StoreSubscriptionHistoryView} from "./store-subscription-history";
import {ConsultationPackagePreparationView} from "./consultation-package-preparation";
import {LiveEventPurchaseHistoryView} from "./live-event-purchase-history";
import {BookingNoticesView} from "./booking-notices";
import {AIPackageHistoryView} from "./ai-package-history";
import type {RescheduleAppointment} from "../../../packages/contracts/src/booking-reschedule-request";

function PersonalCheckIn({identity,booking,onSaved,onSessionLost}:{identity:string,booking:ClientPersonalBooking,onSaved:(receipt:ConfirmedPersonalCheckIn)=>void,onSessionLost:()=>void}){
  const [progress,setProgress]=useState<ClientPersonalCheckInInput["progress_code"]>("UNSURE");
  const [rating,setRating]=useState("");
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState("");
  if(booking.consultation_state!=="COMPLETED")return null;
  if(booking.client_progress)return <p aria-label="Ваша оценка">
    Вы отметили: {personalProgressLabel[booking.client_progress]}
    {booking.match_satisfaction?` · Контакт со специалистом: ${booking.match_satisfaction} из 5`:""}.
  </p>;
  const submit=async(e:React.FormEvent)=>{
    e.preventDefault();
    if(busy)return;
    setBusy(true);setError("");
    try{
      const receipt=await recordPersonalCheckIn(identity,{booking_id:booking.booking_id,progress_code:progress,
        ...(rating?{match_satisfaction:Number(rating)}:{})});
      onSaved(receipt);
    }catch(cause){
      if(cause instanceof PersonalAPIError&&cause.reason==="SESSION"){
        onSessionLost();return;
      }
      setError(cause instanceof Error?cause.message:"Ответ не сохранён.");
    }
    finally{setBusy(false);}
  };
  return <form className="personal-check-in" onSubmit={e=>void submit(e)}>
    <p>Как вы сейчас оцениваете своё состояние? Это ваша личная оценка, не медицинское заключение.</p>
    <label>Самочувствие
      <select value={progress} onChange={e=>setProgress(e.target.value as typeof progress)}>
        {(Object.keys(personalProgressLabel) as Array<typeof progress>).map(code=>
          <option key={code} value={code}>{personalProgressLabel[code]}</option>)}
      </select>
    </label>
    <label>Насколько подошёл специалист (необязательно)
      <select value={rating} onChange={e=>setRating(e.target.value)}>
        <option value="">Не оценивать</option>
        {[1,2,3,4,5].map(n=><option key={n} value={String(n)}>{n} из 5</option>)}
      </select>
    </label>
    <button type="submit" disabled={busy}>{busy?"Сохраняем…":"Сохранить оценку"}</button>
    {error?<p role="alert">{error}</p>:null}
  </form>;
}
function BookingList({identity,items,zone,onSaved,onSessionLost,onRescheduled,onRescheduleUnavailable}:{identity:string,items:ClientPersonalBooking[],zone:string,onSaved?:(receipt:ConfirmedPersonalCheckIn)=>void,onSessionLost?:()=>void,onRescheduled?:(appointment:RescheduleAppointment)=>void;onRescheduleUnavailable?:(bookingID:string)=>void}){
  if(!items.length)return <p className="personal-muted">Здесь пока нет записей.</p>;
  return <ul className="personal-booking-list">{items.map(item=>
    <li className="personal-booking" key={item.booking_id}>
      <div><strong>{item.specialist_name}</strong>
        {item.specialist_profession?<span> · {item.specialist_profession}</span>:null}
      </div>
      <div>Начало: <time dateTime={item.starts_at}>{personalDateTime(item.starts_at,zone)}</time><br/>Окончание: <time dateTime={item.ends_at}>{personalDateTime(item.ends_at,zone)}</time>
        <span className="personal-state">{personalBookingLabel[item.state]}</span>
      </div>
      {item.consultation_state?<p>Консультация: {personalConsultationLabel[item.consultation_state]}</p>:null}
      {item.consultation_purchase?<div aria-label="Оплата консультации">{consultationPurchaseSummary(item.consultation_purchase).map(line=><p key={line}>{line}</p>)}</div>:null}
      <a href={`/bookings/${encodeURIComponent(item.booking_id)}`}>Детали записи</a>
      {onRescheduled&&item.state==="CONFIRMED"&&Date.parse(item.starts_at)>Date.now()?<BookingReschedulePanel bookingID={item.booking_id} labelContext={item.specialist_name} startsAt={item.starts_at} endsAt={item.ends_at} onChanged={onRescheduled} onSessionLost={onSessionLost} onUnavailable={onRescheduleUnavailable}/>:null}
      {onSaved?<PersonalCheckIn key={identity+":"+item.booking_id} identity={identity} booking={item} onSaved={onSaved} onSessionLost={onSessionLost??(()=>{})}/>:null}
    </li>)}</ul>;
}
export default function ClientPersonalView(){
  const [data,setData]=useState<ClientPersonalView|null>(null);
  const [status,setStatus]=useState<"loading"|"ready"|"unauthorized"|"error">("loading");
  const [error,setError]=useState("");
  const [loadingMore,setLoadingMore]=useState(false),[upcomingChecked,setUpcomingChecked]=useState(false),[requestsChecked,setRequestsChecked]=useState(false);
  const [saving,setSaving]=useState(false);
  const [draft,setDraft]=useState<ClientPersonalPreferences|null>(null);
  const epoch=useRef(0);
  const scopeRead=useRef<{epoch:number;promise:Promise<ClientPersonalView>}|null>(null);
  const reload=useCallback(async()=>{
    const current=++epoch.current;
    setStatus("loading");setData(null);setError("");setDraft(null);setLoadingMore(false);setUpcomingChecked(false);setRequestsChecked(false);setSaving(false);
    try{
      const value=await loadClientPersonal();
      if(current!==epoch.current)return;
      setData(value);setDraft(value.preferences);setStatus("ready");
    }catch(e){
      if(current!==epoch.current)return;
      setStatus(e instanceof PersonalAPIError&&e.reason==="SESSION"?"unauthorized":"error");
      setError(e instanceof Error?e.message:"Личный кабинет временно недоступен.");
    }
  },[]);
  useEffect(()=>{
    const changed=()=>void reload();
    let hidden=false;
    const conceal=()=>{hidden=true;epoch.current++;setData(null);setDraft(null);setStatus("loading");setLoadingMore(false);setSaving(false);};
    const visibility=()=>{if(document.visibilityState==="hidden")conceal();else if(hidden){hidden=false;void reload();}};
    void reload();window.addEventListener("apgic:client-session-established",changed);
    document.addEventListener("visibilitychange",visibility);window.addEventListener("pagehide",conceal);window.addEventListener("pageshow",visibility);
    return ()=>{epoch.current++;window.removeEventListener("apgic:client-session-established",changed);document.removeEventListener("visibilitychange",visibility);window.removeEventListener("pagehide",conceal);window.removeEventListener("pageshow",visibility);};
  },[reload]);
  const revokeSession=useCallback(()=>{
    epoch.current++;
    setData(null);setDraft(null);setStatus("unauthorized");setLoadingMore(false);setSaving(false);
    setError("Нет подтверждённой сессии. Войдите повторно.");
  },[]);
  // A scoped proposal 404 cannot distinguish an unsupported booking from
  // a former account. Verify the signed owner again, without remounting
  // waitlist or preference flows when the same ownership is confirmed.
  const revalidateBookingScope=async(bookingID:string)=>{
    const current=epoch.current,identity=data?.identity_id;
    if(!identity)return;
    let read=scopeRead.current;
    if(!read||read.epoch!==current){read={epoch:current,promise:loadClientPersonal("",AbortSignal.timeout(5000))};scopeRead.current=read;}
    try{
      const fresh=await read.promise;
      if(current!==epoch.current)return;
      let scope=personalBookingScope(fresh,identity,bookingID);
      if(scope==="SESSION_CHANGED"){revokeSession();return;}
      if(scope==="NEEDS_EXACT"){
        const exact=await loadClientUpcomingBooking(identity,bookingID,AbortSignal.timeout(5000));
        if(current!==epoch.current)return;
        if(exact){setData(previous=>previous?.identity_id===identity?mergeUpcomingExact(previous,exact):previous);return;}
        scope="BOOKING_REMOVED";
      }
      if(scope==="BOOKING_REMOVED")setData(previous=>previous?.identity_id===identity?
        {...previous,upcoming:previous.upcoming.filter(x=>x.booking_id!==bookingID)}:previous);
    }catch(e){
      if(current!==epoch.current)return;
      if(e instanceof PersonalAPIError&&e.reason==="SESSION")revokeSession();
      else{epoch.current++;setData(null);setDraft(null);setStatus("error");setError("Не удалось подтвердить актуальный личный кабинет.");}
    }finally{if(scopeRead.current===read)scopeRead.current=null;}
  };
  const loadMoreUpcoming=async()=>{
    if(!data||loadingMore)return;
    const cursor=data.next_upcoming_cursor??"",identity=data.identity_id,current=epoch.current;
    setLoadingMore(true);setError("");
    try{
      const value=await loadClientUpcoming(identity,cursor,AbortSignal.timeout(8000));
      if(current!==epoch.current)return;
      setUpcomingChecked(true);
      setData(previous=>previous?.identity_id===identity?mergeUpcomingPage(previous,value,cursor):previous);
    }catch(e){
      if(current!==epoch.current)return;
      if(e instanceof PersonalAPIError&&e.reason==="SESSION"){revokeSession();return;}
      if(e instanceof PersonalAPIError&&e.reason==="STALE"){
        try{
          const fresh=await loadClientUpcoming(identity,"",AbortSignal.timeout(8000));
          if(current!==epoch.current)return;
          setUpcomingChecked(true);setData(previous=>previous?.identity_id===identity?mergeUpcomingPage(previous,fresh,""):previous);
          setError("Предстоящие записи изменились. Список обновлён с начала.");
        }catch(cause){if(current===epoch.current){if(cause instanceof PersonalAPIError&&cause.reason==="SESSION")revokeSession();else setError("Не удалось обновить предстоящие записи.");}}
        return;
      }
      setError("Не удалось подтвердить следующую страницу предстоящих записей.");
    }finally{if(current===epoch.current)setLoadingMore(false);}
  };
  const loadMoreRequests=async()=>{
    if(!data||loadingMore)return;
    const cursor=data.next_request_cursor??"",identity=data.identity_id,current=epoch.current;
    setLoadingMore(true);setError("");
    const apply=(page:Awaited<ReturnType<typeof loadClientRequestPage>>,after:string)=>{
      const merged=mergeRequestPage(data,page,after);
      if(current!==epoch.current)return;
      setRequestsChecked(true);setData(previous=>previous?.identity_id===identity?{...previous,requests:merged.requests,next_request_cursor:merged.next_request_cursor}:previous);
    };
    try{const page=await loadClientRequestPage(identity,cursor,AbortSignal.timeout(8000));if(current===epoch.current)apply(page,cursor);}
    catch(e){
      if(current!==epoch.current)return;
      if(e instanceof PersonalAPIError&&e.reason==="SESSION"){revokeSession();return;}
      if(e instanceof PersonalAPIError&&e.reason==="STALE"){
       try{const fresh=await loadClientRequestPage(identity,"",AbortSignal.timeout(8000));if(current===epoch.current){apply(fresh,"");setError("Запросы изменились. Список обновлён с начала.");}}
       catch(cause){if(current===epoch.current){if(cause instanceof PersonalAPIError&&cause.reason==="SESSION")revokeSession();else setError("Не удалось обновить запросы.");}}return;
      }
      setError("Не удалось подтвердить следующую страницу запросов.");
    }finally{if(current===epoch.current)setLoadingMore(false);}
  };
  const loadMore=async()=>{
    if(!data?.next_history_cursor||loadingMore)return;
    const cursor=data.next_history_cursor,identity=data.identity_id,current=epoch.current;
    setLoadingMore(true);setError("");
    try{
      const value=await loadClientPersonal(cursor,AbortSignal.timeout(8000),identity);
      if(current!==epoch.current)return;
      const merged=mergeHistoryPage(data,value,cursor);
      setData(previous=>previous?.identity_id===identity&&previous.next_history_cursor===cursor?
        {...previous,history:[...previous.history,...value.history],next_history_cursor:merged.next_history_cursor}:previous);
    }catch(e){
      if(current!==epoch.current)return;
      if(e instanceof PersonalAPIError&&e.reason==="SESSION"||(e as {status?:number})?.status===403){revokeSession();return;}
      if(e instanceof PersonalAPIError&&e.reason==="STALE"||(e as {status?:number})?.status===409){
        try{const fresh=await loadClientPersonal("",AbortSignal.timeout(8000),identity);if(current===epoch.current){
          setData(previous=>previous?.identity_id===identity?{...previous,history:fresh.history,next_history_cursor:fresh.next_history_cursor}:previous);
          setError("История изменилась. Список обновлён с начала.");}}
        catch(cause){if(current===epoch.current){if(cause instanceof PersonalAPIError&&cause.reason==="SESSION")revokeSession();else setError("Не удалось обновить историю.");}}return;
      }
      setError(e instanceof Error?e.message:"Не удалось загрузить историю.");
    }finally{if(current===epoch.current)setLoadingMore(false);}
  };
  const save=async(e:React.FormEvent)=>{
    e.preventDefault();
    if(!draft||!data||saving)return;
    const current=epoch.current;
    setSaving(true);setError("");
    try{
      const actual=await saveClientPersonalPreferences(data.identity_id,data.preferences,draft);
      if(current!==epoch.current)return;
      setData(previous=>previous?reconcilePersonalPreferences(previous,data.identity_id,actual):previous);
      setDraft(actual);
    }catch(e){
      if(current===epoch.current){
        if(e instanceof PersonalAPIError&&e.reason==="SESSION"){
          epoch.current++;setData(null);setDraft(null);setStatus("unauthorized");
        }
        if(e instanceof PersonalAPIError&&e.reason==="STALE"){await reload();setError(e.message);return;}
        setError(e instanceof Error?e.message:"Не удалось сохранить настройки.");
      }
    }
    finally{if(current===epoch.current)setSaving(false);}
  };
  const historyEpoch=epoch.current;
  return <section className="personal-main" aria-label="Личный кабинет клиента">
    {status==="loading"?<p role="status">Загружаем ваши записи с сервера…</p>:null}
    {status==="unauthorized"?<div role="alert" className="personal-empty"><p>{error}</p><a href="/#start">Начать подбор</a></div>:null}
    {status==="error"?<>
      <div role="alert" className="personal-empty">
        <p>{error}</p>
        <button type="button" onClick={()=>void reload()}>Повторить</button>
      </div>
      <p className="personal-muted">История и настройки сейчас недоступны. Проверка запроса на удаление работает отдельно и не требует загрузки истории.</p>
      <ClientDeletionRequest onSessionLost={revokeSession}/>
    </>:null}
    {data&&status==="ready"?<>
      <div className="personal-toolbar">
        <p>Добро пожаловать{data.preferences.display_name?`, ${data.preferences.display_name}`:""}.</p>
        <button type="button" onClick={()=>void reload()}>Обновить историю</button>
      </div>
      <div className="personal-grid">
        <section className="personal-section" aria-labelledby="personal-upcoming">
          <h2 id="personal-upcoming">Предстоящие записи</h2>
          <BookingList identity={data.identity_id} items={data.upcoming} zone={data.preferences.time_zone} onRescheduled={appointment=>{if(appointment.state==="CONFIRMED")setData(previous=>previous?reconcilePersonalAppointment(previous,appointment):previous);else void reload();}} onRescheduleUnavailable={bookingID=>void revalidateBookingScope(bookingID)} onSessionLost={revokeSession}/>
          {(data.next_upcoming_cursor||(!upcomingChecked&&data.upcoming.length>=30))&&<button type="button" disabled={loadingMore} onClick={()=>void loadMoreUpcoming()}>{loadingMore?"Загружаем…":data.next_upcoming_cursor?"Показать следующие записи":"Проверить все предстоящие записи"}</button>}
          <a href="/#start">Найти специалиста</a>
        </section>
        <section className="personal-section" aria-labelledby="personal-requests">
          <h2 id="personal-requests">Ваши запросы</h2>
          {!data.requests.length?<p className="personal-muted">Ваши запросы появятся здесь после первого обращения.</p>:
          <ul className="personal-request-list">{data.requests.map(x=><li key={x.id}>
            <strong>{x.state==="CONFIRMED"?"Подтверждённый запрос":"Черновик запроса"}</strong>
            <span>{personalDateTime(x.created_at,data.preferences.time_zone)}</span>
            <p>{x.topics.length?x.topics.join(" · "):"Темы ещё не подтверждены"}</p>
          </li>)}</ul>}
          {(data.next_request_cursor||(!requestsChecked&&data.requests.length>=10))&&<button type="button" disabled={loadingMore} onClick={()=>void loadMoreRequests()}>{loadingMore?"Загружаем…":data.next_request_cursor?"Показать более ранние запросы":"Проверить все запросы"}</button>}
        </section>
      </div>
      <section aria-labelledby="personal-purchases" className="personal-section">
        <h2 id="personal-purchases">Мои покупки</h2>
        <p>Исходные заказы, подтверждённая оплата и доступ. Подготовленный заказ не означает списание.</p>
        <nav aria-label="Категории покупок">
          <a href="#purchase-consultations">Консультации</a>{" · "}<a href="#purchase-academy">Курсы</a>{" · "}<a href="#purchase-live">Мероприятия</a>{" · "}<a href="#purchase-subscriptions">Подписки</a>{" · "}<a href="#purchase-ai">Пакеты ИИ</a>
        </nav>
        <div id="purchase-consultations"><ConsultationPurchaseHistory key={data.identity_id+":consultation-purchases"} expectedIdentity={data.identity_id} zone={data.preferences.time_zone} onSessionLost={revokeSession}/></div>
        <div id="purchase-academy"><AcademyPurchaseHistory key={`purchases-${data.identity_id}`} expectedIdentity={data.identity_id} onSessionLost={revokeSession}/></div>
        <div id="purchase-live"><LiveEventPurchaseHistoryView key={`live-event-purchases-${data.identity_id}`} expectedIdentity={data.identity_id} onSessionLost={revokeSession}/></div>
        <div id="purchase-subscriptions"><StoreSubscriptionHistoryView key={`subscriptions-${data.identity_id}`} expectedIdentity={data.identity_id} onSessionLost={revokeSession}/></div>
        <div id="purchase-ai"><AIPackageHistoryView key={`packages-${data.identity_id}`} expectedIdentity={data.identity_id} onSessionLost={revokeSession}/></div>
      </section>
      <BookingNoticesView key={data.identity_id+":booking-notices"} expectedIdentity={data.identity_id} role="CLIENT" onSessionLost={revokeSession}/>
      <LiveEventPurchaseHistoryView free key={`free-live-event-registrations-${data.identity_id}`} expectedIdentity={data.identity_id} onSessionLost={revokeSession}/>
      <ConsultationPackagePreparationView key={`consultation-packages-${data.identity_id}`} identity={data.identity_id} zone={data.preferences.time_zone} onSessionLost={revokeSession}/>
      <ReservationWithdrawalPanel expectedIdentity={data.identity_id} key={data.identity_id+":reservations"} onChanged={r=>{if(r.booking_materialized)void reload()}}/>
      <ClientWaitlist key={data.identity_id} identity={data.identity_id} bookings={data.upcoming} zone={data.preferences.time_zone} onSessionLost={revokeSession}/>
      <section className="personal-section" id="personal-history" aria-labelledby="personal-history-heading">
        <h2 id="personal-history-heading">История встреч</h2>
        <BookingList identity={data.identity_id} items={data.history} zone={data.preferences.time_zone} onSaved={receipt=>{if(historyEpoch===epoch.current)setData(previous=>previous?reconcilePersonalCheckIn(previous,data.identity_id,receipt):previous);}} onSessionLost={()=>{if(historyEpoch===epoch.current)revokeSession();}}/>
        {data.next_history_cursor?<button type="button" disabled={loadingMore} onClick={()=>void loadMore()}>
          {loadingMore?"Загружаем…":"Показать более ранние записи"}
        </button>:null}
      </section>
      <section className="personal-section" aria-labelledby="personal-profile">
        <h2 id="personal-profile">Персональные настройки</h2>
        <form className="personal-preferences" onSubmit={e=>void save(e)}>
          <label>Как к вам обращаться
            <input maxLength={80} autoComplete="nickname" disabled={saving} value={draft?.display_name??""}
              onChange={e=>setDraft(p=>p?{...p,display_name:e.target.value}:p)}/>
          </label>
          <label>Язык
            <select disabled={saving} value={draft?.locale??"ru"} onChange={e=>setDraft(p=>p?{...p,locale:e.target.value as "ru"|"en"}:p)}>
              <option value="ru">Русский</option><option value="en">English</option>
            </select>
          </label>
          <label>Часовой пояс
            <select disabled={saving} value={draft?.time_zone??"Europe/Moscow"} onChange={e=>setDraft(p=>p?{...p,time_zone:e.target.value}:p)}>
              {Array.from(new Set(["Europe/Moscow","Europe/Amsterdam","Asia/Yekaterinburg","Asia/Novosibirsk","Asia/Vladivostok","UTC",draft?.time_zone].filter((x):x is string=>Boolean(x)))).map(zone=><option key={zone} value={zone}>{zone}</option>)}
            </select>
          </label>
          <button type="submit" disabled={saving}>{saving?"Сохраняем…":"Сохранить настройки"}</button>
        </form>
        <p className="personal-muted">История консультаций и сведения об оплатах поступают только из подтверждённых данных APGIC. Содержимое бесед здесь не хранится.</p>
        <p><a href="/#start">Новый запрос</a></p>
      </section>
      <ClientDeletionRequest onSessionLost={revokeSession}/>
      {error?<p role="alert">{error}</p>:null}
    </>:null}
  </section>;
}
