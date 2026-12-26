"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import type {AIPackageHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {loadClientPersonal,PersonalAPIError} from "./client-personal-api";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money";
import {requireAIPackageHistory} from "../../../packages/contracts/src/ai-package-history";
const labels:Record<string,string>={ACTIVE:"Действует",EXPIRED:"Срок истёк",REVOKED:"Право отозвано",RESTRICTED:"Действуют ограничения аккаунта",UNVERIFIED:"Требуется подтверждение"};
const limit=20;
export function AIPackageHistoryView({expectedIdentity,onSessionLost}:{expectedIdentity:string;onSessionLost:()=>void}){
 const [page,setPage]=useState<AIPackageHistory|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const after=useRef<string[]>([""]);
 const pending=useRef<AbortController|null>(null),opened=useRef(false);
 const expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{
  pending.current?.abort();pending.current=null;
  if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null;}
  setPage(null);setBusy(false);
 },[]);
 const load=useCallback(async():Promise<void>=>{
  clear();setError("");setBusy(true);
  const controller=new AbortController();pending.current=controller;
  const current=()=>pending.current===controller&&!controller.signal.aborted;
  let timer:ReturnType<typeof setTimeout>|undefined;
  const read=async()=>{
   const owner=(await loadClientPersonal("",controller.signal)).identity_id;
   if(!current())throw new Error("AI_PACKAGE_SCOPE_STALE");
   if(owner!==expectedIdentity)throw new Error("AI_PACKAGE_SESSION_CHANGED");
   const query=new URLSearchParams({limit:String(limit)});
   const cursor=after.current.at(-1);if(cursor)query.set("after",cursor);
   const response=await fetch("/v1/finance/ai-packages?"+query,{credentials:"same-origin",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});
   if(!current())throw new Error("AI_PACKAGE_SCOPE_STALE");
   if(response.status===401||response.status===403)throw new Error("AI_PACKAGE_SESSION_CHANGED");
   if(response.status===404){after.current=[""];throw new Error("Страница недоступна. Обновите список.");}
   if(!response.ok)throw new Error("Не удалось получить подтверждённые пакеты.");
   const data=requireAIPackageHistory(await response.json(),limit);
   if(!current())throw new Error("AI_PACKAGE_SCOPE_STALE");
   if(data.identity_id!==expectedIdentity)throw new Error("AI_PACKAGE_SESSION_CHANGED");
   const currentOwner=(await loadClientPersonal("",controller.signal)).identity_id;
   if(!current())throw new Error("AI_PACKAGE_SCOPE_STALE");
   if(currentOwner!==expectedIdentity)throw new Error("AI_PACKAGE_SESSION_CHANGED");
   return data;
  };
  try{
   const data=await Promise.race([read(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(new Error("Сервер не ответил вовремя.")),5000);})]);
   if(!current())return;
   setPage(data);
   const termDelays=data.items.filter(item=>item.state==="ACTIVE").map(item=>Math.max(0,Date.parse(item.valid_until)-Date.parse(data.observed_at)));
   expiry.current=setTimeout(()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();},Math.min(5000,...termDelays));
  }catch(cause){
   if(!current())return;
   if(cause instanceof PersonalAPIError&&cause.reason==="SESSION"||cause instanceof Error&&cause.message==="AI_PACKAGE_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}
   setError(cause instanceof Error&&cause.message!=="AI_PACKAGE_HISTORY_INVALID"?cause.message:"Сервер вернул непроверенные сведения.");
  }finally{if(timer!==undefined)clearTimeout(timer);if(pending.current===controller){controller.abort();pending.current=null;setBusy(false);}}
 },[clear,expectedIdentity,onSessionLost]);
 useEffect(()=>{
  opened.current=false;after.current=[""];clear();setError("");
  const revalidate=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load();};
  const changed=()=>{opened.current=false;after.current=[""];clear();setError("");};
  const retry=setInterval(()=>{if(opened.current&&document.visibilityState==="visible"&&!pending.current&&expiry.current===null)void load();},5000);
  document.addEventListener("visibilitychange",revalidate);window.addEventListener("focus",revalidate);
  window.addEventListener("apgic:client-session-established",changed);window.addEventListener("pagehide",changed);
  return ()=>{document.removeEventListener("visibilitychange",revalidate);window.removeEventListener("focus",revalidate);window.removeEventListener("apgic:client-session-established",changed);window.removeEventListener("pagehide",changed);clearInterval(retry);pending.current?.abort();pending.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[clear,load]);
 return <section className="panel" aria-label="Пакеты ИИ-сессий">
  <h2>Пакеты ИИ-сессий</h2>
  <p>Только подтверждённые пакеты текстовых ИИ-сессий. Сессия учитывается после подтверждения её запуска; неиспользованные единицы не являются деньгами и не переводятся другим пользователям. Покупка пакета через этот раздел пока недоступна.</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;after.current=[""];void load();}}>{busy?"Проверяем…":"Проверить пакеты"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>Нет подтверждённых пакетов на этой странице.</p>:<ul>{page.items.map(item=><li key={item.entitlement_id}>
    <h3>Пакет {item.product_id}</h3>
    <p>Исходный заказ: {formatFinanceMinor(item.amount_minor,item.currency)} · {item.store_method==="APPLE_IAP"?"App Store":"Google Play"}. Не текущая цена и не сумма возврата.</p>
    <p>{labels[item.state]}. Действует до {new Date(item.valid_until).toLocaleString("ru-RU")}.</p>
    <dl><dt>Приобретено сессий</dt><dd>{item.purchased_units}</dd><dt>Использовано</dt><dd>{item.consumed_units}</dd><dt>Ожидает запуска</dt><dd>{item.reserved_units}</dd><dt>Доступно</dt><dd>{item.available_units}</dd></dl>
   </li>)}</ul>}
   <nav aria-label="Страницы пакетов"><button type="button" disabled={after.current.length<2||busy} onClick={()=>{after.current.pop();void load();}}>Предыдущая</button><button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){after.current.push(page.next_cursor);void load();}}}>Следующая</button></nav>
  </>}
 </section>;
}
