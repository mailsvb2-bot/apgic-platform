"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {personalDateTime,consultationPurchasesPath,requireConsultationPurchasePage,consultationPurchaseSummary,personalBookingLabel,type ConsultationPurchasePage} from "../../../packages/contracts/src/client-personal";
export default function ConsultationPurchaseHistory({expectedIdentity,zone,onSessionLost}:{expectedIdentity:string;zone:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<ConsultationPurchasePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const opened=useRef(false),cursors=useRef([""]),active=useRef<AbortController|null>(null);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const current=()=>active.current===controller&&!controller.signal.aborted;
  const timer=setTimeout(()=>controller.abort(),8000);
  try{
   const response=await fetch(consultationPurchasesPath(cursors.current.at(-1)),{cache:"no-store",credentials:"same-origin",headers:{"X-Consultation-Purchase-Identity":expectedIdentity},signal:controller.signal});
   if(!current())return;
   if(response.status===401||response.status===403)throw Error("CONSULTATION_PURCHASE_SESSION_CHANGED");
   if(response.status===404){cursors.current=[""];throw Error("CONSULTATION_PURCHASE_CURSOR_NOT_FOUND");}
   if(!response.ok)throw Error("CONSULTATION_PURCHASE_UNAVAILABLE");
   const result=requireConsultationPurchasePage(await response.json(),expectedIdentity);
   if(current())setPage(result);
  }catch(cause){
   if(active.current!==controller)return;
   if(cause instanceof Error&&cause.message==="CONSULTATION_PURCHASE_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   setPage(null);setError("Не удалось подтвердить заказы консультаций. Обновите список.");
  }finally{clearTimeout(timer);if(active.current===controller){active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost]);
 useEffect(()=>{
  opened.current=false;cursors.current=[""];clear();setError("");
  const revalidate=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();};
  const changed=()=>{opened.current=false;cursors.current=[""];clear();setError("");};
  document.addEventListener("visibilitychange",revalidate);window.addEventListener("focus",revalidate);window.addEventListener("pagehide",changed);window.addEventListener("apgic:client-session-established",changed);
  const timer=setInterval(()=>{if(opened.current&&document.visibilityState==="visible"&&!active.current)void load();},5000);
  return()=>{clearInterval(timer);document.removeEventListener("visibilitychange",revalidate);window.removeEventListener("focus",revalidate);window.removeEventListener("pagehide",changed);window.removeEventListener("apgic:client-session-established",changed);active.current?.abort();active.current=null;};
 },[clear,load]);
 return <section aria-label="Мои заказы консультаций" className="panel">
  <h2>Мои заказы консультаций</h2><p>Заказы расположены по дате оформления, независимо от переносов встреч.</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;cursors.current=[""];void load();}}>{busy?"Проверяем…":"Проверить заказы консультаций"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {personalDateTime(page.observed_at,zone)}</p>
   {page.items.length===0?<p>Заказов консультаций нет.</p>:<ul>{page.items.map(row=><li key={row.order_id}>
    <h3>{row.specialist_name}</h3>
    <p>Заказ оформлен: <time dateTime={row.order_created_at}>{personalDateTime(row.order_created_at,zone)}</time></p>
    <p>Запись: <time dateTime={row.starts_at}>{personalDateTime(row.starts_at,zone)}</time> — <time dateTime={row.ends_at}>{personalDateTime(row.ends_at,zone)}</time>. {personalBookingLabel[row.state]}.</p>
    {consultationPurchaseSummary(row.consultation_purchase).map(line=><p key={line}>{line}</p>)}
    <a href={"/bookings/"+encodeURIComponent(row.booking_id)}>Открыть исходную запись</a>
   </li>)}</ul>}
   <nav aria-label="Страницы заказов консультаций">
    <button type="button" disabled={busy||cursors.current.length<2} onClick={()=>{cursors.current.pop();void load();}}>Предыдущая</button>
    <button type="button" disabled={busy||!page.next_cursor} onClick={()=>{if(page.next_cursor){cursors.current.push(page.next_cursor);void load();}}}>Следующая</button>
   </nav>
  </>}
 </section>;
}
