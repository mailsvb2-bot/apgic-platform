"use client";
import { use, useCallback, useEffect, useState } from "react";
import Link from "next/link";

type LiveEvent={id:string;title:string;description:string;format:string;starts_at:string;ends_at:string;capacity:number;registered:number;state:string;price_minor:number;recording_available:boolean;commercial_status?:string;reserved?:number;paid_reservations_enabled?:boolean};
type SeatHold={id:string;state:string;expires_at:string;payment_available:false;payment_status?:string;refund_status?:string};
type Registration={id:string;event_id:string;state:string;registered_at:string;payment_verified?:boolean};
type MediaGrant={join_url:string;expires_at:string;role:string};
function messageFromError(value:unknown){return value instanceof Error?value.message:"Не удалось выполнить операцию."}
async function api<T>(path:string,method:"GET"|"POST"="GET"):Promise<T>{
 const r=await fetch(path,{method,credentials:"include",cache:"no-store",headers:method==="POST"?{"Content-Type":"application/json"}:{}});
 const json=await r.json().catch(()=>({})) as {error?:{message?:string};message?:string};
 if(!r.ok)throw new Error(json.error?.message||json.message||`Ошибка ${r.status}`);
 return json as T;
}
export default function EventPage({params}:{params:Promise<{id:string}>}){
 const {id}=use(params);
 const [event,setEvent]=useState<LiveEvent|null>(null);
 const [seat,setSeat]=useState<SeatHold|null>(null);
 const [seatKnown,setSeatKnown]=useState(false);
 const [registration,setRegistration]=useState<Registration|null>(null);
 const [registrationState,setRegistrationState]=useState<"CHECKING"|"KNOWN"|"UNAVAILABLE">("CHECKING");
 const [grant,setGrant]=useState<MediaGrant|null>(null);
 const [busy,setBusy]=useState(false);
 const [loading,setLoading]=useState(true);
 const [error,setError]=useState("");
 const [notice,setNotice]=useState("");
 const path=`/v1/live-events/${encodeURIComponent(id)}`;
 const reload=useCallback(async ()=>{
  setRegistrationState("CHECKING");
  try {
   const e=await api<LiveEvent>(path);setEvent(e);
   if(e.price_minor>0){
    setRegistration(null);setSeatKnown(false);
    const hold=await api<{hold:SeatHold|null}>(path+"/seat-hold");
    setSeat(hold.hold);setSeatKnown(true);
   }
   const registrationResponse=await fetch(path+"/registration",{credentials:"include",cache:"no-store"});
   if(registrationResponse.ok){
    const current=await registrationResponse.json() as Registration;
    if(!current||typeof current.state!=="string")throw new Error("Статус регистрации не подтверждён сервером.");
    setRegistration(current);
   }else if(registrationResponse.status===404){
    // Only canonical "not found" means the visitor has no registration.
    setRegistration(null);
   }else{
    throw new Error(registrationResponse.status===401||registrationResponse.status===403
     ?"Для проверки регистрации требуется действующая сессия. Войдите в свой аккаунт."
     :"Состояние регистрации временно недоступно. Повторите проверку перед регистрацией.");
   }
   setRegistrationState("KNOWN");
  }catch(error){
   // Unknown server state must never masquerade as an unregistered visitor.
   setRegistrationState("UNAVAILABLE");
   throw error;
  }
 },[path]);
 useEffect(()=>{let active=true;reload().catch(e=>{if(active)setError(messageFromError(e))}).finally(()=>{if(active)setLoading(false)});return()=>{active=false}},[reload]);
 async function act(operation:"registrations"|"unregister"){
  setBusy(true);setError("");setNotice("");
  try{
   await api(path+"/"+operation,"POST");
   await reload();
   setGrant(null);
   setNotice(operation==="registrations"?"Регистрация подтверждена.":"Регистрация отменена.");
  }catch(e){setError(messageFromError(e))}finally{setBusy(false)}
 }
 async function changeSeat(cancel:boolean){
  setBusy(true);setError("");setSeatKnown(false);
  try{
   const response=await fetch(path+"/seat-hold",{method:cancel?"DELETE":"POST",credentials:"include",cache:"no-store",headers:cancel?{}:{"Idempotency-Key":crypto.randomUUID()}});
   if(!response.ok){const data=await response.json().catch(()=>({}));throw new Error(data.message_safe||data.message||`Ошибка ${response.status}`)}
   await reload();
   setNotice(cancel?"Временный резерв снят.":"Место временно зарезервировано. Оплата и доступ к мероприятию не предоставлены.");
  }catch(e){setError(messageFromError(e))}finally{setBusy(false)}
 }
 async function requestMediaGrant(){
  setBusy(true);setError("");setGrant(null);
  try{
   const response=await api<MediaGrant>(path+"/join","POST");
   if(!response.join_url||!response.expires_at)throw new Error("Медиапровайдер не выдал подтверждённый доступ.");
   setGrant(response);
  }catch(e){setError(messageFromError(e))}finally{setBusy(false)}
 }
 return <main className="site-shell">
  <header className="site-header"><Link className="brand" href="/"><span className="brand-mark">A</span> APGIC</Link><Link href="/live-events">Все мероприятия</Link></header>
  <article className="live-events-panel" aria-live="polite">
   {loading&&<p role="status">Загружаем мероприятие…</p>}
   {event&&<><p className="section-kicker">{event.format}</p><h1>{event.title}</h1><p>{event.description}</p>
    <p><strong>Начало:</strong> {new Date(event.starts_at).toLocaleString("ru-RU")}</p>
    <p><strong>Завершение:</strong> {new Date(event.ends_at).toLocaleString("ru-RU")}</p>
    <p><strong>{event.price_minor>0?"Лимит мест:":"Свободно:"}</strong> {event.price_minor>0?event.capacity:`${Math.max(0,event.capacity-event.registered)} из ${event.capacity}`}</p>
    <p><strong>Стоимость:</strong> {event.price_minor===0?"Бесплатно":new Intl.NumberFormat("ru-RU",{style:"currency",currency:"RUB"}).format(event.price_minor/100)}</p>
    {event.price_minor>0 && registration?.state!=="REGISTERED" && <section aria-label="Временный резерв">
      <p role="status">{event.commercial_status==="RESERVATION_ONLY"?"Временный резерв не является оплатой или регистрацией. Доступ в эфир не выдаётся.":"Резервирование и оплата недоступны."}</p>
      {seatKnown && seat?.payment_status==="CAPTURED" && seat?.refund_status && seat.refund_status!=="NONE" && <p role="status">{seat.refund_status==="SUCCEEDED"?"Возврат по этому резерву подтверждён банком.":seat.refund_status==="REQUESTED"?"Полный возврат запрошен, банковское исполнение ещё не подтверждено.":"Статус возврата уточняется; деньги не считаются возвращёнными до подтверждения банка."}</p>}
      {seatKnown && seat?.state==="ACTIVE" && <><p>Ваш резерв до {new Date(seat.expires_at).toLocaleString("ru-RU")}. Оплата недоступна.</p><button disabled={busy} type="button" onClick={()=>void changeSeat(true)}>Снять резерв</button></>}
      {seatKnown && seat?.state!=="ACTIVE" && seat?.state!=="CONSUMED" && seat?.refund_status!=="REQUESTED" && seat?.payment_status!=="AWAITING_CONFIRMATION" && event.state==="PUBLISHED" && event.commercial_status==="RESERVATION_ONLY" && <button type="button" disabled={busy||event.capacity<=event.registered+(event.reserved||0)} onClick={()=>void changeSeat(false)}>Временно зарезервировать место (до 10 минут, без оплаты)</button>}
      {!seatKnown && <button type="button" disabled={busy} onClick={()=>void reload().catch(e=>setError(messageFromError(e)))}>Проверить мой резерв</button>}
    </section>}
    <p>Запись трансляции: {event.recording_available?"Предусмотрена с отдельным согласием":"не ведётся"}</p>
    {registrationState==="UNAVAILABLE"&&<div role="alert"><p>Статус участия не подтверждён. Повторная регистрация и вход в эфир заблокированы до проверки.</p><button type="button" disabled={busy} onClick={()=>{setError("");void reload().catch(e=>setError(messageFromError(e)))}}>Повторить проверку регистрации</button></div>}
    {registrationState==="CHECKING"&&<p role="status">Проверяем вашу регистрацию…</p>}
    {registrationState==="KNOWN"&&registration?.state==="REGISTERED"?<div>
     <p role="status">{event.price_minor>0?(registration.payment_verified?"Подтверждена оплата и регистрация.":"Регистрация сохранена, но право доступа не подтверждено."):"Вы зарегистрированы."}</p>
     <div className="live-action-row">
      <button type="button" disabled={busy||(event.price_minor>0&&!registration.payment_verified)} onClick={()=>void requestMediaGrant()}>Получить защищённый вход в эфир</button>
      {event.price_minor===0?<button type="button" disabled={busy} onClick={()=>void act("unregister")}>Отменить регистрацию</button>:<p>Отмена платной регистрации требует подтверждённого возврата. Автоматическая отмена пока недоступна.</p>}
     </div>
     {grant&&<p role="status">
      UCR подтвердил доступ до {new Date(grant.expires_at).toLocaleTimeString("ru-RU")}.{" "}
      <a href={grant.join_url} target="_blank" rel="noopener noreferrer">Войти в групповую медиасессию</a>.
     </p>}
    </div>:event.price_minor===0&&registrationState==="KNOWN"&&(!registration||registration.state==="CANCELLED")?<button type="button" disabled={busy||event.state!=="PUBLISHED"||event.capacity<=event.registered||event.price_minor!==0} onClick={()=>void act("registrations")}>Зарегистрироваться бесплатно</button>:null}
   </>}
   {notice&&<p role="status">{notice}</p>}
   {error&&<p role="alert">{error}</p>}
  </article>
 </main>
}
