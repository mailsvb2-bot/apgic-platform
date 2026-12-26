"use client";

import {useEffect,useRef,useState} from "react";
import {useAsyncControlFocus} from "./use-async-control-focus";
import type {ClientPersonalBooking} from "../../../packages/contracts/src/client-personal";

import {confirmSpecificWaitlistHold,readSpecificWaitlistHold,validEntries,waitlistStatus,waitlistNoticeText,specificWaitlistDays,specificWaitlistPreference,confirmedSpecificWaitlistPreference,type SpecificWaitlistDays,type Hold,type Entry} from "../../../packages/contracts/src/client-waitlist";
import {confirmWaitlistTransfer,readOwnedBookingStatus} from "../../../packages/contracts/src/booking-status-client";
import {createConsultationViewAuthority,validConsultationBookingID} from "../../../packages/contracts/src/consultation-access";
class WaitlistError extends Error {
  constructor(public status:number,message:string){super(message);}
}
async function request(path:string,method="GET",body?:unknown,identity?:string){
  const res=await fetch(path,{method,credentials:"include",cache:"no-store",headers:{"Content-Type":"application/json",...(identity?{"X-Waitlist-Identity":identity}:{})},...(body===undefined?{}:{body:JSON.stringify(body)})});
  if(!res.ok){
    const value=await res.json().catch(()=>null);
    throw new WaitlistError(res.status,typeof value?.message_safe==="string"?value.message_safe:"Лист ожидания недоступен.");
  }
  return res.status===204?null:res.json();
}
export function JoinSpecificWaitlist({intentID,specialistID}:{intentID:string;specialistID:string}){
  const lock=useRef(false);
  const [busy,setBusy]=useState(false);
  const [message,setMessage]=useState("");
  const [days,setDays]=useState<SpecificWaitlistDays>(14);
  async function join(){
    if(lock.current)return;
    lock.current=true;setBusy(true);setMessage("");
    try{
      const preference=specificWaitlistPreference(intentID,specialistID,days);
      const saved=await request("/v1/client/waitlist","POST",preference);
      if(!confirmedSpecificWaitlistPreference(saved,preference))throw new Error("Сохранение не подтверждено.");
      setMessage("Запрос сохранён. Подходящее время появится в личном кабинете.");
    }catch(e){setMessage(e instanceof Error?e.message:"Не удалось сохранить запрос.");}
    finally{lock.current=false;setBusy(false);}
  }
  return <div><label>Ожидать до <select disabled={busy} value={days} onChange={e=>{const value=Number(e.target.value) as SpecificWaitlistDays;if(specificWaitlistDays.includes(value))setDays(value);}}>{specificWaitlistDays.map(value=><option key={value} value={value}>{value} дней</option>)}</select></label>
    <button type="button" disabled={busy} onClick={()=>void join()}>В лист ожидания</button>
    {message?<p role="status">{message} <a href="/personal">Личный кабинет</a></p>:null}</div>;
}

export default function ClientWaitlist({bookings,zone,onSessionLost,identity}:{bookings:ClientPersonalBooking[];zone:string;onSessionLost:()=>void;identity:string}){
 const scopedRequest=(path:string,method="GET",body?:unknown)=>request(path,method,body,identity);
  const [entries,setEntries]=useState<Entry[]|null>(null);
  const [error,setError]=useState("");
  const [busy,setBusy]=useState(false);
  const focus=useAsyncControlFocus(busy);
  const lock=useRef(false);
  const authority=useRef(createConsultationViewAuthority()).current;
  function fail(e:unknown){
    if((e instanceof WaitlistError&&[401,403].includes(e.status))||
       (e instanceof Error&&["BOOKING_SESSION_REQUIRED","ORDER_SESSION_REQUIRED"].includes(e.message))){
      focus.clear();authority.invalidate();setBusy(false);lock.current=false;setEntries(null);onSessionLost();return;
    }
    setError("Операция не подтверждена. Обновите лист ожидания и проверьте запись.");
  }
  async function reload(current:()=>boolean){
    const value=await scopedRequest("/v1/client/waitlist");
    if(!current())return;
    if(!validEntries(value,identity))throw new Error("Некорректный ответ листа ожидания.");
    setEntries(value.entries);
  }
  async function run(action:(current:()=>boolean)=>Promise<void>){
    if(lock.current)return;
    const current=authority.capture();
    focus.capture();lock.current=true;setBusy(true);setError("");
    try{await action(current);}catch(e){if(current()){setEntries(null);fail(e);}}
    finally{if(current()){lock.current=false;setBusy(false);}}
  }
  useEffect(()=>{
    authority.invalidate();lock.current=false;
    void run(reload);
    const changed=()=>{authority.invalidate();lock.current=false;setEntries(null);setBusy(false);if(document.visibilityState==="visible")void run(reload);};
    document.addEventListener("visibilitychange",changed);
    window.addEventListener("apgic:client-session-established",changed);
    const timer=window.setInterval(()=>{if(document.visibilityState==="visible")void run(reload);},60000);
    return ()=>{authority.invalidate();window.clearInterval(timer);document.removeEventListener("visibilitychange",changed);window.removeEventListener("apgic:client-session-established",changed);};
  },[authority,identity]);
  const format=(iso:string)=>new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short",timeZone:zone}).format(new Date(iso));
  const entryLabel=(action:string,e:Entry)=>action+": "+(e.specialist_name??"Выбранная услуга")+" · до "+format(e.request.before);
  async function openBooking(bookingID:string,current:()=>boolean){
    if(!current()||!validConsultationBookingID(bookingID))throw new Error("BOOKING_STATUS_INVALID");
    const fresh=await readOwnedBookingStatus({baseURL:window.location.origin},bookingID);
    if(fresh.state!=="CONFIRMED")throw new Error("BOOKING_STATUS_INVALID");
    if(current())window.location.assign("/bookings/"+encodeURIComponent(bookingID));
  }
  async function resume(h:Hold,current:()=>boolean){
    if(!current())return;
    if(h.booking_state==="CONFIRMED"){await openBooking(h.booking_id,current);return;}
    sessionStorage.setItem("apgic:current-hold-id",h.id);
    window.location.assign("/#previous-booking");
  }
  return <section ref={element=>{focus.scope.current=element;}} className="personal-section" aria-label="Лист ожидания">
    <h2>Лист ожидания</h2>
    <p>Подбор не резервирует время. Более ранняя запись переносится только в рамках той же услуги с сохранением заказа и оплаты. Другой специалист требует отдельного согласованного финансового сценария.</p>
    <button ref={focus.fallback} type="button" disabled={busy} onClick={()=>void run(reload)}>Проверить лист ожидания</button>
    {bookings.filter(b=>b.state==="CONFIRMED"&&Date.parse(b.starts_at)>Date.now()).map(b=><div key={b.booking_id}>
      <span>{b.specialist_name} · {format(b.starts_at)}</span>
      <button type="button" aria-label={"Найти более раннюю консультацию: "+b.specialist_name+" · "+format(b.starts_at)} disabled={busy} onClick={()=>void run(async current=>{
        const saved=await scopedRequest("/v1/client/waitlist","POST",{mode:"EARLIER",booking_id:b.booking_id});
        if(!current())return;
        if(saved?.mode!=="EARLIER"||saved.booking_id!==b.booking_id||!validConsultationBookingID(saved.id))throw new Error("Ожидание не подтверждено.");
        await reload(current);
      })}>Найти более раннюю консультацию</button>
    </div>)}
    {busy?<p role="status">Проверяем лист ожидания…</p>:null}
    {entries?.length===0?<p role="status">Нет запросов ожидания.</p>:null}
    {entries?.map(e=><article key={e.request.id}>
      <h3>{e.request.mode==="EARLIER"?"Более ранняя консультация":e.specialist_name??"Выбранный специалист"}</h3>
      <p>До {format(e.request.before)}</p>
      {waitlistStatus(e)==="AVAILABLE"?<p role="status">Есть подходящее время. Проверьте актуальные предложения.</p>:null}
      {waitlistNoticeText(e)?<p>{waitlistNoticeText(e)}</p>:null}
      {e.request.rescheduled?<p>Перенос выполнен. {e.request.booking_id&&validConsultationBookingID(e.request.booking_id)?<button type="button" aria-label={entryLabel("Открыть перенесённую запись",e)} disabled={busy} onClick={()=>void run(current=>openBooking(e.request.booking_id!,current))}>Открыть перенесённую запись</button>:null}</p>:e.hold?<><p>Резервирование: {e.hold.booking_state}</p><button type="button" aria-label={entryLabel(e.hold.booking_state==="CONFIRMED"?"Открыть запись":"Продолжить оформление",e)} disabled={busy} onClick={()=>void run(async current=>{
          const fresh=await readSpecificWaitlistHold(scopedRequest,e.request.id,e.hold!,current,identity);
          if(current()){setEntries(fresh.entries);await resume(fresh.hold,current);}
        })}>{e.hold.booking_state==="CONFIRMED"?"Открыть запись":"Продолжить оформление"}</button></>:waitlistStatus(e)==="EXPIRED"?<p>Срок ожидания истёк.</p>:waitlistStatus(e)==="UNAVAILABLE"?<p>Выбранная услуга сейчас недоступна. Можно прекратить ожидание.</p>:waitlistStatus(e)!=="AVAILABLE"?<p>Подходящего времени пока нет.</p>:<ul>{e.candidates.map(c=><li key={c.slot.id}>
        {c.display_name} · {format(c.slot.starts_at)} · {e.request.mode==="EARLIER"?"Без повторной оплаты":new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB"}).format(c.price_minor/100)}
        <button type="button" aria-label={(e.request.mode==="EARLIER"?"Перенести запись":"Принять время")+": "+c.display_name+" · "+format(c.slot.starts_at)} disabled={busy} onClick={()=>void run(async current=>{
          if(e.request.mode==="EARLIER"){
            if(!e.request.booking_id)throw new Error("Запись отсутствует.");
            const result=await confirmWaitlistTransfer({baseURL:window.location.origin},e.request.id,c.slot.id,e.request.booking_id,c.slot.starts_at,undefined,current);
            if(current())window.location.assign("/bookings/"+encodeURIComponent(result.booking_id));
            return;
          }
          const verified=await confirmSpecificWaitlistHold(scopedRequest,e.request.id,c.slot.id,current,identity);
          if(current()){setEntries(verified.entries);await resume(verified.hold,current);}
        })}>{e.request.mode==="EARLIER"?"Перенести запись":"Принять время"}</button>
      </li>)}</ul>}
      <button type="button" aria-label={entryLabel(e.hold?"Убрать из листа ожидания (запись сохраняется)":"Прекратить ожидание",e)} disabled={busy} onClick={()=>void run(async current=>{await scopedRequest("/v1/client/waitlist/"+encodeURIComponent(e.request.id),"DELETE");if(current())await reload(current);})}>{e.hold?"Убрать из листа ожидания (запись сохраняется)":"Прекратить ожидание"}</button>
    </article>)}
    {error?<p role="alert">{error}</p>:null}
  </section>;
}
