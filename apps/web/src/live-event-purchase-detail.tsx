"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {loadClientPersonal} from "./client-personal-api";
import {livePurchaseDetailPath,requireLivePurchaseDetail,livePurchaseDetailLines,type LivePurchaseDetail} from "../../../packages/contracts/src/live-event-purchase-history";
export function LiveEventPurchaseDetailView({id}:{id:string}){
 const [detail,setDetail]=useState<LivePurchaseDetail|null>(null),[error,setError]=useState(""),[busy,setBusy]=useState(false);
 const active=useRef<AbortController|null>(null);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setDetail(null);setBusy(false);},[]);
 const load=useCallback(async(openCurrent=false)=>{
  clear();setError("");setBusy(true);
  const c=new AbortController();active.current=c;const current=()=>active.current===c&&!c.signal.aborted;
  const timer=setTimeout(()=>{if(current()){clear();setError("Не удалось подтвердить исходный резерв.");}},8000);
  try{
   const before=await loadClientPersonal("",c.signal);
   if(!current())return;
   const response=await fetch(livePurchaseDetailPath(id),{credentials:"same-origin",cache:"no-store",headers:{"X-Live-Identity":before.identity_id,Accept:"application/json"},signal:c.signal});
   if(!response.ok)throw new Error("UNAVAILABLE");
   const value=requireLivePurchaseDetail(await response.json(),before.identity_id,id);
   const after=await loadClientPersonal("",c.signal);
   if(!current())return;
   if(after.identity_id!==before.identity_id)throw new Error("SESSION_CHANGED");
   if(openCurrent){
    if(!value.current_reservation||!["PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(value.item.event_state))throw new Error("RESERVATION_CHANGED");
    window.location.assign("/live-events/"+encodeURIComponent(value.item.event_id));return;
   }
   setDetail(value);
  }catch{if(current())setError("Не удалось подтвердить исходный резерв.");}
  finally{clearTimeout(timer);if(current()){active.current=null;setBusy(false);}}
 },[id,clear]);
 useEffect(()=>{
  void load();
  const refresh=()=>{clear();if(document.visibilityState==="visible")void load();};
  const hide=()=>clear();
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);window.addEventListener("pagehide",hide);window.addEventListener("apgic:client-session-established",refresh);
  const interval=setInterval(()=>{if(document.visibilityState==="visible"&&!active.current)void load();},5000);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("pagehide",hide);window.removeEventListener("apgic:client-session-established",refresh);clearInterval(interval);active.current?.abort();active.current=null;};
 },[load,clear]);
 return <section className="panel" aria-label="Исходный резерв мероприятия"><h1>Исходный резерв мероприятия</h1>
 <a href="/personal#purchase-live">Вернуться к покупкам мероприятий</a><p>Здесь только проверка ранее созданного резерва; финансовых операций нет.</p>
 <button type="button" disabled={busy} onClick={()=>void load()}>{busy?"Проверяем…":"Проверить исходный резерв"}</button>
 {error&&<p role="alert">{error}</p>}
 {detail&&<><h2>{detail.item.title}</h2>{livePurchaseDetailLines(detail).map((line,i)=><p key={i}>{line}</p>)}
 {detail.current_reservation&&["PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(detail.item.event_state)&&<button type="button" disabled={busy} onClick={()=>void load(true)}>Открыть карточку текущего мероприятия</button>}</>}
 </section>;
}
