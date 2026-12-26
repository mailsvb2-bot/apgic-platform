"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import type {LiveEventPurchaseHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {livePurchasePath,requireLiveEventPurchaseHistory,livePurchaseRefreshMS,livePurchaseLines,livePurchaseDetailsPath,livePurchaseDetailsLabel} from "../../../packages/contracts/src/live-event-purchase-history";
export function LiveEventPurchaseHistoryView({expectedIdentity,onSessionLost}:{expectedIdentity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<LiveEventPurchaseHistory|null>(null);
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
    (async()=>{const res=await fetch(livePurchasePath(path.current.at(-1)),{credentials:"same-origin",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});return {status:res.status,ok:res.ok,value:res.ok?await res.json():null};})(),
    new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error("LIVE_PURCHASE_TIMEOUT")),5000);}),
   ]);
   if(!current())return;
   if(response.status===401||response.status===403)throw new Error("LIVE_PURCHASE_SESSION_CHANGED");
   if(response.status===404){path.current=[""];throw new Error("LIVE_PURCHASE_UNAVAILABLE");}
   if(!response.ok)throw new Error("LIVE_PURCHASE_UNAVAILABLE");
   const result=requireLiveEventPurchaseHistory(response.value,expectedIdentity);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(cause instanceof Error&&cause.message==="LIVE_PURCHASE_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   setError("Не удалось подтвердить историю мероприятий на сервере. Обновите список.");
  }finally{if(timer!==undefined)clearTimeout(timer);if(active.current===controller){controller.abort();active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost]);
 useEffect(()=>{
  opened.current=false;path.current=[""];clear();setError("");
  const revalidate=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();};
  const changed=()=>{opened.current=false;path.current=[""];clear();setError("");};
  const refresh=()=>{if(opened.current&&document.visibilityState==="visible"&&!active.current)void load();};
  document.addEventListener("visibilitychange",revalidate);window.addEventListener("focus",revalidate);window.addEventListener("pagehide",changed);window.addEventListener("apgic:client-session-established",changed);
  const timer=setInterval(refresh,livePurchaseRefreshMS);
  return ()=>{document.removeEventListener("visibilitychange",revalidate);window.removeEventListener("focus",revalidate);window.removeEventListener("pagehide",changed);window.removeEventListener("apgic:client-session-established",changed);clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 return <section className="panel" aria-label="Мои платные мероприятия">
  <h2>Мои платные мероприятия</h2>
  <p>Ваши резервы, оплата, регистрация и возвраты. Право на вход проверяется отдельно; этот раздел не выполняет финансовых операций.</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;path.current=[""];void load();}}>{busy?"Проверяем…":"Проверить мероприятия"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>Нет платных резервов на этой странице.</p>:<ul>{page.items.map(item=><li key={item.id}>
    <h3>{item.title}</h3><time dateTime={item.starts_at}>{new Date(item.starts_at).toLocaleString("ru-RU")}</time>
    {livePurchaseLines(item).map(line=><p key={line}>{line}</p>)}
    {livePurchaseDetailsPath(item)&&<a href={livePurchaseDetailsPath(item)}>{livePurchaseDetailsLabel(item)}</a>}
   </li>)}</ul>}
   <nav aria-label="Страницы мероприятий">
    <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
    <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
   </nav>
  </>}
 </section>;
}
