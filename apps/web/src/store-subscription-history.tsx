"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import type {StoreSubscriptionHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {subscriptionHistoryPath,subscriptionHistoryPage,subscriptionHistoryError,subscriptionHistoryRefreshMS,subscriptionStateLabels,subscriptionPurchaseLabel,subscriptionNoticeLabel} from "../../../packages/contracts/src/store-subscription-history";
export function StoreSubscriptionHistoryView({expectedIdentity,onSessionLost}:{expectedIdentity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<StoreSubscriptionHistory|null>(null);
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
    (async()=>{const res=await fetch(subscriptionHistoryPath(path.current.at(-1)),{credentials:"same-origin",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});return {status:res.status,ok:res.ok,value:res.ok?await res.json():null};})(),
    new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error("SUBSCRIPTION_TIMEOUT")),5000);}),
   ]);
   if(!current())return;
   const result=subscriptionHistoryPage(response,expectedIdentity);
   if(current())setPage(result);
  }catch(cause){
   if(!current())return;
   if(cause instanceof Error&&cause.message==="SUBSCRIPTION_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   if(cause instanceof Error&&cause.message==="SUBSCRIPTION_CURSOR_NOT_FOUND")path.current=[""];
   setError(subscriptionHistoryError(cause));
  }finally{if(timer!==undefined)clearTimeout(timer);if(active.current===controller){controller.abort();active.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost]);
 useEffect(()=>{
  opened.current=false;path.current=[""];clear();setError("");
  const revalidate=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();};
  const changed=()=>{opened.current=false;path.current=[""];clear();setError("");};
  const refresh=()=>{if(opened.current&&document.visibilityState==="visible"&&!active.current)void load();};
  document.addEventListener("visibilitychange",revalidate);window.addEventListener("focus",revalidate);window.addEventListener("pagehide",changed);window.addEventListener("apgic:client-session-established",changed);
  const timer=setInterval(refresh,subscriptionHistoryRefreshMS);
  return ()=>{document.removeEventListener("visibilitychange",revalidate);window.removeEventListener("focus",revalidate);window.removeEventListener("pagehide",changed);window.removeEventListener("apgic:client-session-established",changed);clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 return <section className="panel" aria-label="Подписки в магазинах приложений">
  <h2>Подписки в магазинах приложений</h2>
  <p>Показываем подтверждённые права в APGIC и последнее полученное событие магазина. Продление и отмена выполняются в исходном магазине, а не в APGIC. Срок и дата следующего списания пока не подтверждены.</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;path.current=[""];void load();}}>{busy?"Проверяем…":"Проверить подписки"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>Нет подтверждённых записей о подписках на этой странице.</p>:<ul>{page.items.map(item=><li key={item.entitlement_id}>
    <h3>{item.product_ref}</h3>
    <p>{subscriptionStateLabels[item.access_state]}. Право по подписке: {item.access_allowed?"действует":"не действует"}.</p>
    <p>{subscriptionPurchaseLabel(item.access_state)} {new Date(item.purchase_recorded_at).toLocaleString("ru-RU")}{item.provider_observed_at?"; последнее событие "+new Date(item.provider_observed_at).toLocaleString("ru-RU"):"; дальнейшее состояние магазина пока не подтверждено"}.</p>
    <p>Срок окончания: неизвестен.</p>
    {subscriptionNoticeLabel(item)&&<p role="status">{subscriptionNoticeLabel(item)}</p>}
    {item.management.action==="MANAGE_EXTERNALLY"?<a href={item.management.management_target} target="_blank" rel="noopener noreferrer">Управлять подпиской в магазине</a>:<p>Путь управления не подтверждён. Обратитесь в поддержку.</p>}
   </li>)}</ul>}
   <nav aria-label="Страницы подписок">
    <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
    <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
   </nav>
  </>}
 </section>;
}
