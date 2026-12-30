"use client";
import { use, useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import {parseClientPersonalView} from "../../../../../packages/contracts/src/client-personal";
import {participantAttendanceLine,requireParticipantAttendance} from "../../../../../packages/contracts/src/live-event-participant-attendance";
import {LiveEventCalendarExportLink} from "../../../src/booking-calendar-export";
import {liveCalendarAvailable} from "../../../../../packages/contracts/src/booking-calendar-export";
import {openWebFreeLiveEvent} from "../../../src/free-live-entry";
import {requireLiveEventNotices,liveEventNoticeLine} from "../../../../../packages/contracts/src/live-event-notices";
import type {LiveRegistration} from "../../../../../packages/contracts/src/r9-live-events";
import {changeFreeRegistration,freeRegistrationMutationPath,requireLiveRegistration,type FreeRegistrationScope} from "../../../../../packages/contracts/src/free-live-registration";
import {requireLiveSeatReadback,liveSeatCanCancel,liveSeatCanReserve,liveSeatLines,changeLiveSeat,sameLiveSeatBasis,type LiveSeatHold,type LiveSeatReadback} from "../../../../../packages/contracts/src/live-event-seat";

type LiveEvent={id:string;title:string;description:string;format:string;starts_at:string;ends_at:string;capacity:number;registered:number;state:string;price_minor:number;recording_available:boolean;commercial_status?:string;reserved?:number;paid_reservations_enabled?:boolean};

type Registration=LiveRegistration;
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
 const [registrationIdentity,setRegistrationIdentity]=useState("");
 const [registrationConditional,setRegistrationConditional]=useState(false);
 const [registrationState,setRegistrationState]=useState<"CHECKING"|"KNOWN"|"UNAVAILABLE">("CHECKING");
 const entryEpoch=useRef(0),entryLock=useRef(false),readEpoch=useRef(0);
 const [busy,setBusy]=useState(false);
 const [loading,setLoading]=useState(true);
 const [error,setError]=useState("");
 const [notice,setNotice]=useState("");
 const path=`/v1/live-events/${encodeURIComponent(id)}`;
 const readFreeScope=useCallback(async(expected:string|undefined,current:()=>boolean):Promise<FreeRegistrationScope>=>{
  const owner=async()=>{
   try{return parseClientPersonalView(await api<unknown>("/v1/client/personal")).identity_id;}
   catch{throw new Error("Для проверки регистрации требуется действующая сессия. Войдите в свой аккаунт.");}
  };
  if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  const actor=await owner();
  if(!current()||expected&&actor!==expected)throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  const response=await fetch(path+"/registration",{credentials:"include",cache:"no-store",headers:{"X-Live-Identity":actor}});
  if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  let registration:Registration|null=null;
  if(response.ok)registration=requireLiveRegistration(await response.json(),id,actor);
  else if(response.status!==404)throw new Error(response.status===401||response.status===403?"Для проверки регистрации требуется действующая сессия. Войдите в свой аккаунт.":"Состояние регистрации временно недоступно. Повторите проверку перед регистрацией.");
  if(!current()||await owner()!==actor||!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  return {identity:actor,registration,conditional:response.headers.get("X-Live-Registration-Conditional")==="v1"};
 },[path,id]);
 const reload=useCallback(async (expectedIdentity?:string)=>{
  const epoch=++readEpoch.current,active=()=>epoch===readEpoch.current;
  setRegistrationState("CHECKING");setRegistration(null);setRegistrationIdentity("");setRegistrationConditional(false);setSeat(null);setSeatIdentity("");setSeatKnown(false);
  try {
   const e=await api<LiveEvent>(path);if(!active())return;setEvent(e);
   let actor=expectedIdentity,seatResult:LiveSeatReadback|undefined;
   if(e.price_minor===0){
    const scope=await readFreeScope(actor,active);if(!active())return;
    if(scope.registration?.event_state==="CANCELLED"&&e.state!=="CANCELLED")setEvent({...e,state:"CANCELLED"});
    setRegistration(scope.registration);setRegistrationIdentity(scope.identity);setRegistrationConditional(scope.conditional);setRegistrationState("KNOWN");return;
   }
   if(e.price_minor>0){
    setRegistration(null);setSeatKnown(false);
    const response=await fetch(path+"/seat-hold",{credentials:"include",cache:"no-store",headers:expectedIdentity?{"X-Live-Identity":expectedIdentity}:{}});
    if(!response.ok)throw new Error("Состояние резерва не подтверждено.");
    const readback=requireLiveSeatReadback(await response.json(),id,expectedIdentity);if(!active())return;
    setSeat(readback.hold);setSeatIdentity(readback.identity_id);actor=readback.identity_id;seatResult=readback;setSeatKnown(true);
   }
   const registrationResponse=await fetch(path+"/registration",{credentials:"include",cache:"no-store",headers:actor?{"X-Live-Identity":actor}:{}});
   if(!active())return;
   if(registrationResponse.ok){
    const current=await registrationResponse.json() as Registration;if(!active())return;
    if(!current||current.event_id!==id||typeof current.state!=="string"||(actor&&current.identity_id!==actor))throw new Error("Статус регистрации не подтверждён сервером.");
    current.notices=requireLiveEventNotices(current.notices);
    if(requireParticipantAttendance(current.attendance)!==undefined){
     const owner=parseClientPersonalView(await api<unknown>("/v1/client/personal"));
     if(!active())return;
     if(owner.identity_id!==current.identity_id)throw new Error("Сессия изменена. Повторите проверку.");
    }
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
   setRegistrationState("KNOWN");return seatResult;
  }catch(error){
   // Unknown server state must never masquerade as an unregistered visitor.
   if(!active())return;setRegistrationState("UNAVAILABLE");
   throw error;
  }
 },[path,id,readFreeScope]);
 useEffect(()=>{
  let active=true;
  const reset=()=>{entryEpoch.current++;readEpoch.current++;if(entryLock.current)setBusy(false);entryLock.current=false;setRegistration(null);setRegistrationIdentity("");setRegistrationConditional(false);setRegistrationState("CHECKING");setSeat(null);setSeatIdentity("");setSeatKnown(false);setNotice("");};
  const read=()=>{reset();reload().catch(e=>{if(active)setError(messageFromError(e))}).finally(()=>{if(active)setLoading(false)});};
  const visibility=()=>{reset();if(document.visibilityState==="visible")read();};
  read();
  window.addEventListener("apgic:client-session-established",read);window.addEventListener("pagehide",reset);document.addEventListener("visibilitychange",visibility);
  return()=>{active=false;entryEpoch.current++;readEpoch.current++;entryLock.current=false;window.removeEventListener("apgic:client-session-established",read);window.removeEventListener("pagehide",reset);document.removeEventListener("visibilitychange",visibility);};
 },[reload]);
 useEffect(()=>{
  if(!seatKnown||!seatIdentity||busy||!(seat?.payment_status==="AWAITING_CONFIRMATION"||["REQUESTED","SENT","PENDING","AMBIGUOUS"].includes(seat?.refund_status??"")))return;
  const timer=setTimeout(()=>{if(document.visibilityState==="visible")void reload(seatIdentity).catch(e=>setError(messageFromError(e)));},5000);
  return()=>clearTimeout(timer);
 },[seatKnown,seatIdentity,busy,seat,reload]);
 async function act(operation:"registrations"|"unregister"){
  if(entryLock.current||document.visibilityState!=="visible"||!event||event.price_minor!==0||registrationState!=="KNOWN"||!registrationIdentity||!registrationConditional)return;
  entryLock.current=true;const epoch=++entryEpoch.current,current=()=>epoch===entryEpoch.current&&document.visibilityState==="visible";
  const expected=registrationIdentity;
  setBusy(true);setError("");setNotice("");
  try{
   const result=await changeFreeRegistration(id,{identity:expected,registration,conditional:registrationConditional},operation,current,()=>readFreeScope(expected,current),async headers=>{
    const response=await fetch(freeRegistrationMutationPath(id,operation),{method:"POST",credentials:"include",cache:"no-store",redirect:"error",headers});
    if(!response.ok)throw Object.assign(new Error("Действие недоступно."),{status:response.status});
    return await response.json();
   });
   if(!current())return;
   setRegistration(result);setRegistrationIdentity(expected);setRegistrationState("KNOWN");
   setNotice(result.state==="REGISTERED"?"Текущая регистрация подтверждена.":"Текущая регистрация отменена.");
   const fresh=await api<LiveEvent>(path).catch(()=>null);
   if(current()&&fresh?.id===id)setEvent(fresh);
  }catch{if(current()){setRegistration(null);setRegistrationIdentity("");setRegistrationConditional(false);setRegistrationState("UNAVAILABLE");setError("Действие не подтверждено. Повторите проверку регистрации.");}}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
 }
 async function changeSeat(cancel:boolean){
  if(entryLock.current||document.visibilityState!=="visible"||!seatKnown||!seatIdentity||(cancel?!liveSeatCanCancel(seat):!liveSeatCanReserve(seat)))return;
  const expected=seatIdentity,basis:LiveSeatReadback={identity_id:expected,event_id:id,hold:seat};
  entryLock.current=true;const epoch=++entryEpoch.current,current=()=>epoch===entryEpoch.current&&document.visibilityState==="visible";
  readEpoch.current++;setBusy(true);setError("");setNotice("");setSeatKnown(false);
  try{
   const read=async()=>{
    if(!current())throw new Error("LIVE_SEAT_SESSION_CHANGED");
    const response=await fetch(path+"/seat-hold",{credentials:"include",cache:"no-store",redirect:"error",headers:{"X-Live-Identity":expected}});
    if(!response.ok)throw Object.assign(new Error("Состояние резерва не подтверждено."),{status:response.status});
    return requireLiveSeatReadback(await response.json(),id,expected);
   };
   const result=await changeLiveSeat(basis,cancel?"CANCEL":"RESERVE",current,read,async()=>{
    const response=await fetch(path+"/seat-hold",{method:cancel?"DELETE":"POST",credentials:"include",cache:"no-store",redirect:"error",headers:cancel?{"X-Live-Identity":expected,"X-Live-Hold":seat!.id}:{"X-Live-Identity":expected,"Idempotency-Key":crypto.randomUUID()}});
    if(!response.ok)throw Object.assign(new Error("Действие недоступно."),{status:response.status});
    return cancel?null:await response.json();
   });
   if(!current())return;
   const latest=await reload(expected);if(!current())return;
   setNotice(result.confirmed&&latest&&sameLiveSeatBasis(result.readback.hold,latest.hold)?(cancel?"Исходный резерв снят.":"Место временно зарезервировано. Оплата и доступ к мероприятию не предоставлены."):"Действие не подтверждено. Показан текущий резерв.");
  }catch(e){if(current()){setError("Действие не подтверждено. Повторите проверку резерва.");setSeat(null);setSeatIdentity("");setSeatKnown(false);}}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
 }
 async function requestMediaGrant(){
  if(entryLock.current||document.visibilityState!=="visible"||!event||event.price_minor!==0||registrationState!=="KNOWN"||registration?.state!=="REGISTERED"||!["PUBLISHED","LIVE"].includes(registration.event_state??""))return;
  entryLock.current=true;const epoch=++entryEpoch.current,current=()=>epoch===entryEpoch.current&&document.visibilityState==="visible";
  setBusy(true);setError("");setNotice("");
  try{
   const opened=await openWebFreeLiveEvent({eventID:id,registrationID:registration.id,identity:registration.identity_id},current,uri=>{
    // Do not store or expose a reusable provider URL in the DOM. Explicit
    // click opens the fresh grant in this tab, without referring URL.
    const link=document.createElement("a");link.href=uri;link.referrerPolicy="no-referrer";link.rel="noreferrer";document.body.appendChild(link);link.click();link.remove();
   });
   if(opened&&current())setNotice("Защищённый вход открыт. Факт участия подтверждает медиасервис.");
  }catch{if(current()){setError("Не удалось подтвердить защищённый вход. Обновите регистрацию и повторите проверку.");setRegistrationState("UNAVAILABLE");setRegistration(null);}}
  finally{if(current()){entryLock.current=false;setBusy(false);}}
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
    {registrationState==="KNOWN"&&registration&&<p role="status">{participantAttendanceLine(registration.attendance)}</p>}
    {event.state==="CANCELLED"&&event.price_minor===0&&<p role="status">Мероприятие отменено. Доступ к эфиру закрыт.</p>}
    <p>Запись трансляции: {event.recording_available?"Предусмотрена с отдельным согласием":"не ведётся"}</p>
    {registrationState==="UNAVAILABLE"&&<div role="alert"><p>Статус участия не подтверждён. Повторная регистрация и вход в эфир заблокированы до проверки.</p><button type="button" disabled={busy} onClick={()=>{setError("");void reload().catch(e=>setError(messageFromError(e)))}}>Повторить проверку регистрации</button></div>}
    {event.price_minor===0&&registrationState==="KNOWN"&&!registrationConditional&&<p role="status">Изменение регистрации временно недоступно. Обновите страницу позднее.</p>}
    {registrationState==="CHECKING"&&<p role="status">Проверяем вашу регистрацию…</p>}
    {event.state!=="CANCELLED"&&registrationState==="KNOWN"&&registration?.state==="REGISTERED"?<div>
     <p role="status">{event.price_minor>0?(registration.payment_verified?"Подтверждена оплата и регистрация.":"Регистрация сохранена, но право доступа не подтверждено."):"Вы зарегистрированы."}</p>
     <div className="live-action-row">
      {liveCalendarAvailable(registration.event_state??"",registration.state,event.price_minor===0||registration.payment_verified===true,event.ends_at)&&<LiveEventCalendarExportLink eventID={event.id}/>}
      {event.price_minor===0&&["PUBLISHED","LIVE"].includes(registration.event_state??"")?<button type="button" disabled={busy} onClick={()=>void requestMediaGrant()}>Получить защищённый вход в эфир</button>:event.price_minor>0?<p>Платный вход в эфир пока не настроен. Оплата и регистрация не являются медиадоступом.</p>:null}
      {event.price_minor===0?<button type="button" disabled={busy||!registrationConditional} onClick={()=>void act("unregister")}>Отменить регистрацию</button>:<p>Отмена платной регистрации требует подтверждённого возврата. Автоматическая отмена пока недоступна.</p>}
     </div>

    </div>:event.price_minor===0&&registrationState==="KNOWN"&&(!registration||registration.state==="CANCELLED")?<button type="button" disabled={busy||!registrationConditional||event.state!=="PUBLISHED"||event.capacity<=event.registered||event.price_minor!==0} onClick={()=>void act("registrations")}>Зарегистрироваться бесплатно</button>:null}
   </>}
   {notice&&<p role="status">{notice}</p>}
   {error&&<p role="alert">{error}</p>}
  </article>
 </main>
}
