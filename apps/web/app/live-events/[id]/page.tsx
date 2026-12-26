"use client";
import { use, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import {requireLiveEventNotices,liveEventNoticeLine} from "../../../../../packages/contracts/src/live-event-notices";
import type {LiveEventNotice} from "../../../../../packages/contracts/src/generated/apgic-v1";
import {requireLiveSeatReadback,liveSeatCanCancel,liveSeatCanReserve,liveSeatLines,type LiveSeatHold} from "../../../../../packages/contracts/src/live-event-seat";

type LiveEvent={id:string;title:string;description:string;format:string;starts_at:string;ends_at:string;capacity:number;registered:number;state:string;price_minor:number;recording_available:boolean;commercial_status?:string;reserved?:number;paid_reservations_enabled?:boolean};

type Registration={id:string;event_id:string;identity_id:string;state:string;registered_at:string;payment_verified?:boolean;event_state?:string;notices?:LiveEventNotice[]};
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
 const [seat,setSeat]=useState<LiveSeatHold|null>(null);
 const [seatIdentity,setSeatIdentity]=useState("");
 const [seatKnown,setSeatKnown]=useState(false);
 const [registration,setRegistration]=useState<Registration|null>(null);
 const [registrationState,setRegistrationState]=useState<"CHECKING"|"KNOWN"|"UNAVAILABLE">("CHECKING");
 const [grant,setGrant]=useState<MediaGrant|null>(null);
 const [busy,setBusy]=useState(false);
 const [loading,setLoading]=useState(true);
 const [error,setError]=useState("");
 const [notice,setNotice]=useState("");
 const path=`/v1/live-events/${encodeURIComponent(id)}`;
 const reload=useCallback(async (expectedIdentity?:string)=>{
  setRegistrationState("CHECKING");setRegistration(null);setGrant(null);
  try {
   const e=await api<LiveEvent>(path);setEvent(e);
   let actor=expectedIdentity;
   if(e.price_minor>0){
    setRegistration(null);setSeatKnown(false);
    const response=await fetch(path+"/seat-hold",{credentials:"include",cache:"no-store",headers:expectedIdentity?{"X-Live-Identity":expectedIdentity}:{}});
    if(!response.ok)throw new Error("Состояние резерва не подтверждено.");
    const readback=requireLiveSeatReadback(await response.json(),id,expectedIdentity);
    setSeat(readback.hold);setSeatIdentity(readback.identity_id);actor=readback.identity_id;setSeatKnown(true);
   }
   const registrationResponse=await fetch(path+"/registration",{credentials:"include",cache:"no-store",headers:actor?{"X-Live-Identity":actor}:{}});
   if(registrationResponse.ok){
    const current=await registrationResponse.json() as Registration;
    if(!current||typeof current.state!=="string"||(actor&&current.identity_id!==actor))throw new Error("Статус регистрации не подтверждён сервером.");
    current.notices=requireLiveEventNotices(current.notices);
    if(current.event_state==="CANCELLED"&&e.state!=="CANCELLED")setEvent({...e,state:"CANCELLED"});
    if(current.notices.some(n=>(n.purpose==="LIVE_EVENT_REGISTERED"||n.purpose==="LIVE_EVENT_REMINDER")&&(e.state==="CANCELLED"||current.event_state==="CANCELLED"||current.state!=="REGISTERED")))throw new Error("Статус уведомлений не подтверждён.");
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
 },[path,id]);
 useEffect(()=>{let active=true;reload().catch(e=>{if(active)setError(messageFromError(e))}).finally(()=>{if(active)setLoading(false)});return()=>{active=false}},[reload]);
 useEffect(()=>{
  if(!seatKnown||!seatIdentity||busy||!(seat?.payment_status==="AWAITING_CONFIRMATION"||["REQUESTED","SENT","PENDING","AMBIGUOUS"].includes(seat?.refund_status??"")))return;
  const timer=setTimeout(()=>{if(document.visibilityState==="visible")void reload(seatIdentity).catch(e=>setError(messageFromError(e)));},5000);
  return()=>clearTimeout(timer);
 },[seatKnown,seatIdentity,busy,seat,reload]);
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
  if(!seatKnown||!seatIdentity||(cancel?!liveSeatCanCancel(seat):!liveSeatCanReserve(seat)))return;
  const expected=seatIdentity;
  setBusy(true);setError("");setSeatKnown(false);
  try{
   const response=await fetch(path+"/seat-hold",{method:cancel?"DELETE":"POST",credentials:"include",cache:"no-store",headers:cancel?{"X-Live-Identity":expected,"X-Live-Hold":seat!.id}:{"X-Live-Identity":expected,"Idempotency-Key":crypto.randomUUID()}});
   if(!response.ok){const data=await response.json().catch(()=>({}));throw new Error(data.message_safe||data.message||`Ошибка ${response.status}`)}
   await reload(expected);
   setNotice(cancel?"Исходный резерв обработан. Проверен текущий статус.":"Место временно зарезервировано. Оплата и доступ к мероприятию не предоставлены.");
  }catch(e){setError(messageFromError(e));await reload(expected).catch(()=>{})}finally{setBusy(false)}
 }
 async function requestMediaGrant(){
  if(!event||event.price_minor>0||event.state==="CANCELLED"||registration?.state!=="REGISTERED")return;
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
    {event.price_minor>0 && (event.state==="CANCELLED"||registration?.state!=="REGISTERED") && <section aria-label="Временный резерв">
      <p role="status">{event.state==="CANCELLED"?"Мероприятие отменено. Доступ к эфиру закрыт.":event.commercial_status==="RESERVATION_ONLY"?"Временный резерв не является оплатой или регистрацией. Доступ в эфир не выдаётся.":"Резервирование и оплата недоступны."}</p>
      {seatKnown&&seat&&liveSeatLines(seat).map(line=><p key={line} role="status">{line}</p>)}
      {seatKnown&&seat?.state==="ACTIVE"&&<p>Новая оплата недоступна.</p>}
      {seatKnown&&liveSeatCanCancel(seat)&&<button disabled={busy} type="button" onClick={()=>void changeSeat(true)}>Снять резерв</button>}
      {seatKnown&&liveSeatCanReserve(seat)&&event.state==="PUBLISHED"&&event.commercial_status==="RESERVATION_ONLY"&&<button type="button" disabled={busy||event.capacity<=event.registered+(event.reserved||0)} onClick={()=>void changeSeat(false)}>Временно зарезервировать место (до 10 минут, без оплаты)</button>}
      {!seatKnown && <button type="button" disabled={busy} onClick={()=>void reload().catch(e=>setError(messageFromError(e)))}>Проверить мой резерв</button>}
    </section>}
    {registrationState==="KNOWN"&&!!registration?.notices?.length&&<section aria-label="Уведомления о мероприятии">
      {registration.notices.map((n,i)=><p key={n.purpose+n.created_at+i}>{liveEventNoticeLine(n)}</p>)}
    </section>}
    {event.state==="CANCELLED"&&event.price_minor===0&&<p role="status">Мероприятие отменено. Доступ к эфиру закрыт.</p>}
    <p>Запись трансляции: {event.recording_available?"Предусмотрена с отдельным согласием":"не ведётся"}</p>
    {registrationState==="UNAVAILABLE"&&<div role="alert"><p>Статус участия не подтверждён. Повторная регистрация и вход в эфир заблокированы до проверки.</p><button type="button" disabled={busy} onClick={()=>{setError("");void reload().catch(e=>setError(messageFromError(e)))}}>Повторить проверку регистрации</button></div>}
    {registrationState==="CHECKING"&&<p role="status">Проверяем вашу регистрацию…</p>}
    {event.state!=="CANCELLED"&&registrationState==="KNOWN"&&registration?.state==="REGISTERED"?<div>
     <p role="status">{event.price_minor>0?(registration.payment_verified?"Подтверждена оплата и регистрация.":"Регистрация сохранена, но право доступа не подтверждено."):"Вы зарегистрированы."}</p>
     <div className="live-action-row">
      {event.price_minor===0?<button type="button" disabled={busy} onClick={()=>void requestMediaGrant()}>Получить защищённый вход в эфир</button>:<p>Платный вход в эфир пока не настроен. Оплата и регистрация не являются медиадоступом.</p>}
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
