"use client";

import {useEffect,useRef,useState} from "react";
import type {ClientPersonalBooking} from "../../../packages/contracts/src/client-personal";

type Hold={id:string;booking_id:string;booking_state:string;expires_at:string};
type Entry={request:{id:string;mode:"SPECIFIC"|"EARLIER";before:string;booking_id?:string;rescheduled?:boolean;availability_notified_at?:string};candidates:{slot:{id:string;starts_at:string};price_minor:number;currency:string;display_name:string}[];hold?:Hold};
class WaitlistError extends Error {
  constructor(public status:number,message:string){super(message);}
}
async function request(path:string,method="GET",body?:unknown){
  const res=await fetch(path,{method,credentials:"include",cache:"no-store",headers:{"Content-Type":"application/json"},...(body===undefined?{}:{body:JSON.stringify(body)})});
  if(!res.ok){
    const value=await res.json().catch(()=>null);
    throw new WaitlistError(res.status,typeof value?.message_safe==="string"?value.message_safe:"Лист ожидания недоступен.");
  }
  return res.status===204?null:res.json();
}
function validHold(h:unknown):h is Hold{
  if(!h||typeof h!=="object")return false;
  const v=h as Hold;
  return typeof v.id==="string"&&!!v.id&&typeof v.booking_id==="string"&&!!v.booking_id&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(v.booking_state)&&Number.isFinite(Date.parse(v.expires_at));
}
function validEntries(value:unknown):value is {entries:Entry[]}{
  if(!value||typeof value!=="object")return false;
  const entries=(value as {entries?:Entry[]}).entries;
  return Array.isArray(entries)&&entries.every(e=>e&&e.request&&typeof e.request.id==="string"&&["SPECIFIC","EARLIER"].includes(e.request.mode)&&Number.isFinite(Date.parse(e.request.before))&&Array.isArray(e.candidates)&&e.candidates.every(c=>c&&c.slot&&typeof c.slot.id==="string"&&Number.isFinite(Date.parse(c.slot.starts_at))&&Number.isSafeInteger(c.price_minor)&&c.price_minor>0&&c.currency==="RUB"&&typeof c.display_name==="string")&&(!e.hold||validHold(e.hold)));
}
export function JoinSpecificWaitlist({intentID,specialistID}:{intentID:string;specialistID:string}){
  const lock=useRef(false);
  const [busy,setBusy]=useState(false);
  const [message,setMessage]=useState("");
  const [days,setDays]=useState("14");
  async function join(){
    if(lock.current)return;
    lock.current=true;setBusy(true);setMessage("");
    try{
      const before=new Date(Date.now()+Number(days)*86400000).toISOString();
      const saved=await request("/v1/client/waitlist","POST",{help_intent_id:intentID,mode:"SPECIFIC",specialist_id:specialistID,before});
      if(!saved?.id||saved.mode!=="SPECIFIC"||saved.specialist_id!==specialistID||saved.help_intent_id!==intentID)throw new Error("Сохранение не подтверждено.");
      setMessage("Запрос сохранён. Подходящее время появится в личном кабинете.");
    }catch(e){setMessage(e instanceof Error?e.message:"Не удалось сохранить запрос.");}
    finally{lock.current=false;setBusy(false);}
  }
  return <div><label>Ожидать до <select disabled={busy} value={days} onChange={e=>setDays(e.target.value)}><option value="7">7 дней</option><option value="14">14 дней</option><option value="30">30 дней</option></select></label>
    <button type="button" disabled={busy} onClick={()=>void join()}>В лист ожидания</button>
    {message?<p role="status">{message} <a href="/personal">Личный кабинет</a></p>:null}</div>;
}

export default function ClientWaitlist({bookings,zone,onSessionLost}:{bookings:ClientPersonalBooking[];zone:string;onSessionLost:()=>void}){
  const [entries,setEntries]=useState<Entry[]|null>(null);
  const [error,setError]=useState("");
  const [busy,setBusy]=useState(false);
  const lock=useRef(false);
  const alive=useRef(false);
  function fail(e:unknown){
    if(!alive.current)return;
    if(e instanceof WaitlistError&&[401,403].includes(e.status)){setEntries(null);onSessionLost();return;}
    setError(e instanceof Error?e.message:"Лист ожидания недоступен.");
  }
  async function reload(){
    const value=await request("/v1/client/waitlist");
    if(!validEntries(value))throw new Error("Некорректный ответ листа ожидания.");
    if(alive.current)setEntries(value.entries);
  }
  async function run(action:()=>Promise<void>){
    if(lock.current)return;
    lock.current=true;setBusy(true);setError("");
    try{await action();}catch(e){if(alive.current)setEntries(null);fail(e);}
    finally{lock.current=false;if(alive.current)setBusy(false);}
  }
  useEffect(()=>{
    alive.current=true;
    void run(reload);
    const timer=window.setInterval(()=>{if(document.visibilityState==="visible")void run(reload);},60000);
    return ()=>{alive.current=false;window.clearInterval(timer);};
  },[]);
  const format=(iso:string)=>new Intl.DateTimeFormat("ru-RU",{dateStyle:"medium",timeStyle:"short",timeZone:zone}).format(new Date(iso));
  function resume(h:Hold){
    if(h.booking_state==="CONFIRMED"){window.location.assign("/bookings/"+encodeURIComponent(h.booking_id));return;}
    sessionStorage.setItem("apgic:current-hold-id",h.id);
    window.location.assign("/#previous-booking");
  }
  return <section className="personal-section" aria-label="Лист ожидания">
    <h2>Лист ожидания</h2>
    <p>Подбор не резервирует время. Более ранняя запись переносится только в рамках той же услуги с сохранением заказа и оплаты. Другой специалист требует отдельного согласованного финансового сценария.</p>
    <button type="button" disabled={busy} onClick={()=>void run(reload)}>Проверить лист ожидания</button>
    {bookings.filter(b=>b.state==="CONFIRMED"&&Date.parse(b.starts_at)>Date.now()).map(b=><div key={b.booking_id}>
      <span>{b.specialist_name} · {format(b.starts_at)}</span>
      <button type="button" disabled={busy} onClick={()=>void run(async()=>{
        await request("/v1/client/waitlist","POST",{mode:"EARLIER",booking_id:b.booking_id});
        await reload();
      })}>Найти более раннюю консультацию</button>
    </div>)}
    {entries?.length===0?<p>Нет запросов ожидания.</p>:null}
    {entries?.map(e=><article key={e.request.id}>
      <h3>{e.request.mode==="EARLIER"?"Более ранняя консультация":"Выбранный специалист"}</h3>
      <p>До {format(e.request.before)}</p>
      {e.request.availability_notified_at&&e.candidates.length>0?<p role="status">Появилось подходящее время. Проверьте актуальные предложения.</p>:null}
      {e.request.rescheduled?<p>Перенос выполнен. <a href={"/bookings/"+encodeURIComponent(e.request.booking_id??"")}>Открыть запись</a></p>:e.hold?<><p>Резервирование: {e.hold.booking_state}</p><button type="button" disabled={busy} onClick={()=>resume(e.hold!)}>{e.hold.booking_state==="CONFIRMED"?"Открыть запись":"Продолжить оформление"}</button></>:e.candidates.length===0?<p>Подходящего времени пока нет.</p>:<ul>{e.candidates.map(c=><li key={c.slot.id}>
        {c.display_name} · {format(c.slot.starts_at)} · {e.request.mode==="EARLIER"?"Без повторной оплаты":new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB"}).format(c.price_minor/100)}
        <button type="button" disabled={busy} onClick={()=>void run(async()=>{
          if(e.request.mode==="EARLIER"){
            const result=await request("/v1/client/waitlist/"+encodeURIComponent(e.request.id)+"/reschedule","POST",{slot_id:c.slot.id});
            if(result?.booking_id!==e.request.booking_id||result.state!=="CONFIRMED"||Date.parse(result.starts_at)!==Date.parse(c.slot.starts_at))throw new Error("Перенос не подтверждён.");
            if(alive.current)window.location.assign("/bookings/"+encodeURIComponent(result.booking_id));
            return;
          }
          const h=await request("/v1/client/waitlist/"+encodeURIComponent(e.request.id)+"/accept","POST",{slot_id:c.slot.id});
          if(!validHold(h))throw new Error("Резервирование не подтверждено.");
          if(alive.current)resume(h);
        })}>{e.request.mode==="EARLIER"?"Перенести запись":"Принять время"}</button>
      </li>)}</ul>}
      <button type="button" disabled={busy} onClick={()=>void run(async()=>{await request("/v1/client/waitlist/"+encodeURIComponent(e.request.id),"DELETE");await reload();})}>Прекратить ожидание</button>
    </article>)}
    {error?<p role="alert">{error}</p>:null}
  </section>;
}
