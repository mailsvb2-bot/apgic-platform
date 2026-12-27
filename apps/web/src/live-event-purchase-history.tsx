"use client";
import {LiveEventCalendarExportLink} from "./booking-calendar-export";
import {liveCalendarAvailable} from "../../../packages/contracts/src/booking-calendar-export";
import {useCallback,useEffect,useRef,useState} from "react";
import type {LiveEventPurchaseHistory,FreeLiveRegistrationHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {livePurchasePath,requireLiveEventPurchaseHistory,livePurchaseRefreshMS,livePurchaseLines,livePurchaseDetailsPath,livePurchaseDetailsLabel} from "../../../packages/contracts/src/live-event-purchase-history";
import {freeLiveHistoryPath,requireFreeLiveRegistrationHistory,freeLiveRegistrationLines,freeLiveDetailsPath} from "../../../packages/contracts/src/free-live-registration-history";
export function LiveEventPurchaseHistoryView({expectedIdentity,onSessionLost,free=false}:{expectedIdentity:string;onSessionLost:()=>void;free?:boolean}){
 const [page,setPage]=useState<LiveEventPurchaseHistory|FreeLiveRegistrationHistory|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const path=useRef<string[]>([""]);
 const opened=useRef(false);
 const active=useRef<AbortController|null>(null);
 const clear=useCallback(()=>{
  active.current?.abort();active.current=null;setPage(null);setBusy(false);
 },[]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const current=()=>active.current===controller&&!controller.signal.aborted;
  let timer:ReturnType<typeof setTimeout>|undefined;
  try{
   const response=await Promise.race([
    (async()=>{const res=await fetch(free?freeLiveHistoryPath(path.current.at(-1)):livePurchasePath(path.current.at(-1)),{credentials:"same-origin",cache:"no-store",headers:{Accept:"application/json","X-Live-Identity":expectedIdentity},signal:controller.signal});return {status:res.status,ok:res.ok,value:res.ok?await res.json():null};})(),
    new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error("LIVE_PURCHASE_TIMEOUT")),5000);}),
   ]);
   if(!current())return;
   if(response.status===401||response.status===403)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
   if(response.status===404){path.current=[""];throw new Error("LIVE_PURCHASE_UNAVAILABLE");}
   if(!response.ok)throw new Error("LIVE_PURCHASE_UNAVAILABLE");
   const result=free?requireFreeLiveRegistrationHistory(response.value,expectedIdentity):requireLiveEventPurchaseHistory(response.value,expectedIdentity);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(cause instanceof Error&&["LIVE_PURCHASE_SESSION_CHANGED","LIVE_FREE_HISTORY_SESSION_CHANGED"].includes(cause.message)){opened.current=false;clear();onSessionLost();return;}
   setError("Не удалось подтвердить историю мероприятий на сервере. Обновите список.");
  }finally{if(timer!==undefined)clearTimeout(timer);if(active.current===controller){controller.abort();active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost,free]);
 useEffect(()=>{
  opened.current=false;path.current=[""];clear();setError("");
  const revalidate=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();};
  const changed=()=>{opened.current=false;path.current=[""];clear();setError("");};
  const refresh=()=>{if(opened.current&&document.visibilityState==="visible"&&!active.current)void load();};
  document.addEventListener("visibilitychange",revalidate);window.addEventListener("focus",revalidate);window.addEventListener("pagehide",changed);window.addEventListener("apgic:client-session-established",changed);
  const timer=setInterval(refresh,livePurchaseRefreshMS);
  return ()=>{document.removeEventListener("visibilitychange",revalidate);window.removeEventListener("focus",revalidate);window.removeEventListener("pagehide",changed);window.removeEventListener("apgic:client-session-established",changed);clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 return <section className="panel" aria-label={free?"Мои бесплатные мероприятия":"Мои платные мероприятия"}>
  <h2>{free?"Мои бесплатные мероприятия":"Мои платные мероприятия"}</h2>
  <p>{free?"Ваши регистрации и уведомления, включая отменённые и завершённые мероприятия. Вход проверяется отдельно.":"Ваши резервы, оплата, регистрация и возвраты. Платный вход пока не настроен; этот раздел не выполняет финансовых операций."}</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;path.current=[""];void load();}}>{busy?"Проверяем…":"Проверить мероприятия"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>{free?"Нет бесплатных регистраций на этой странице.":"Нет платных резервов на этой странице."}</p>:<ul>{page.items.map(item=><li key={item.id}>
    <h3>{item.title}</h3><time dateTime={item.starts_at}>{new Date(item.starts_at).toLocaleString("ru-RU")}</time>
    {("payment_status" in item?livePurchaseLines(item):freeLiveRegistrationLines(item)).map((line,i)=><p key={line+i}>{line}</p>)}
    {("payment_status" in item?livePurchaseDetailsPath(item):freeLiveDetailsPath(item))&&<a href={"payment_status" in item?livePurchaseDetailsPath(item):freeLiveDetailsPath(item)}>{"payment_status" in item?livePurchaseDetailsLabel(item):"Открыть мероприятие"}</a>}
    {liveCalendarAvailable(item.event_state,item.registration_state,"payment_status" in item?item.payment_verified:true,"ends_at" in item?item.ends_at:undefined)&&<p><LiveEventCalendarExportLink eventID={item.event_id}/></p>}
   </li>)}</ul>}
   <nav aria-label="Страницы мероприятий">
    <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
    <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
   </nav>
  </>}
 </section>;
}
