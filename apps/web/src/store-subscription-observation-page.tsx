"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import type {StoreSubscriptionObservationPage} from "../../../packages/contracts/src/generated/apgic-v1";
import {storeObservationPath,requireStoreObservationPage} from "../../../packages/contracts/src/store-subscription-observation-page";
import {subscriptionObservationLabel,subscriptionStateLabels} from "../../../packages/contracts/src/store-subscription-history";
import {loadClientPersonal} from "./client-personal-api";
export function StoreSubscriptionObservationPageView({id}:{id:string}){
 const [page,setPage]=useState<StoreSubscriptionObservationPage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const path=useRef<string[]>([""]),active=useRef<AbortController|null>(null);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setPage(null);setBusy(false);},[]);
 const load=useCallback(async()=>{
  clear();setBusy(true);setError("");const c=new AbortController();active.current=c;
  const current=()=>active.current===c&&!c.signal.aborted;
  const timer=setTimeout(()=>{if(current()){clear();setError("Проверка истории не завершилась.");}},8000);
  try{
   const before=await loadClientPersonal("",c.signal);if(!current())return;
   const afterCursor=path.current.at(-1)??"";
   const res=await fetch(storeObservationPath(id,afterCursor),{credentials:"same-origin",cache:"no-store",headers:{"X-Subscription-Identity":before.identity_id,Accept:"application/json"},signal:c.signal});
   if(!res.ok)throw Error("UNAVAILABLE");
   const value=requireStoreObservationPage(await res.json(),before.identity_id,id,afterCursor);
   const after=await loadClientPersonal("",c.signal);if(!current())return;
   if(before.identity_id!==after.identity_id)throw Error("SESSION_CHANGED");
   setPage(value);
  }catch{if(current())setError("Не удалось подтвердить историю этой подписки.");}
  finally{clearTimeout(timer);if(current()){active.current=null;setBusy(false);}}
 },[id,clear]);
 useEffect(()=>{
  path.current=[""];void load();
  const refresh=()=>{clear();if(document.visibilityState==="visible")void load();};
  const hide=()=>clear();
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);window.addEventListener("pagehide",hide);window.addEventListener("apgic:client-session-established",refresh);
  const timer=setInterval(()=>{if(document.visibilityState==="visible"&&!active.current)void load();},5000);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("pagehide",hide);window.removeEventListener("apgic:client-session-established",refresh);clearInterval(timer);active.current?.abort();active.current=null;};
 },[load,clear]);
 return <section className="panel" aria-label="Полная история подписки"><h1>Полная история подписки</h1>
 <a href="/personal#purchase-subscriptions">Вернуться к подпискам</a><p>Только подписанные изменения доступа. Автоматическое подтверждение продления не подключено; история не подтверждает новое списание или возврат.</p>
 <button type="button" disabled={busy} onClick={()=>{path.current=[""];void load();}}>Проверить сначала</button>
 {error&&<p role="alert">{error}</p>}
 {page&&<><p>Идентификатор подписки для поддержки: <code>{page.entitlement_id}</code></p><p>Текущее состояние: {subscriptionStateLabels[page.access_state]}.</p>
 {page.items.length?<ol>{page.items.map(row=><li key={row.event_id}>{subscriptionObservationLabel(row)}</li>)}</ol>:<p>Нет подписанных наблюдений на этой странице.</p>}
 <nav aria-label="Страницы истории подписки"><button disabled={busy||path.current.length<2} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button><button disabled={busy||!page.next_cursor} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button></nav>
 </>}
 </section>;
}
