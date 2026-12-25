"use client";
import {useEffect,useRef,useState} from "react";
import type {AIPackageHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {loadClientPersonal} from "./client-personal-api";
import {formatFinanceMinor} from "../../../packages/contracts/src/finance-money";
import {requireAIPackageHistory} from "../../../packages/contracts/src/ai-package-history";
const labels:Record<string,string>={ACTIVE:"Действует",EXPIRED:"Срок истёк",REVOKED:"Право отозвано",RESTRICTED:"Действуют ограничения аккаунта",UNVERIFIED:"Требуется подтверждение"};
const limit=20;
export function AIPackageHistoryView(){
 const [page,setPage]=useState<AIPackageHistory|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const after=useRef<string[]>([""]);
 const pending=useRef<AbortController|null>(null);
 const expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 function clear(){
  pending.current?.abort();pending.current=null;
  if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null;}
  setPage(null);setBusy(false);
 }
 async function load(){
  clear();setError("");setBusy(true);
  const controller=new AbortController();pending.current=controller;
  const timer=setTimeout(()=>controller.abort(),8000);
  try{
   const owner=(await loadClientPersonal("",controller.signal)).identity_id;
   if(pending.current!==controller||controller.signal.aborted)return;
   const query=new URLSearchParams({limit:String(limit)});
   const cursor=after.current.at(-1);if(cursor)query.set("after",cursor);
   const response=await fetch("/v1/finance/ai-packages?"+query,{credentials:"include",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});
   if(response.status===401||response.status===403)throw new Error("Сессия не подтверждена.");
   if(response.status===404){after.current=[""];throw new Error("Страница недоступна. Обновите список.");}
   if(!response.ok)throw new Error("Не удалось получить подтверждённые пакеты.");
   const data=requireAIPackageHistory(await response.json(),limit);
   const currentOwner=(await loadClientPersonal("",controller.signal)).identity_id;
   if(owner!==currentOwner||data.identity_id!==owner)throw new Error("Сессия не подтверждена.");
   if(pending.current!==controller||controller.signal.aborted)return;
   setPage(data);
   const termDelays=data.items.filter(item=>item.state==="ACTIVE").map(item=>Math.max(0,Date.parse(item.valid_until)-Date.parse(data.observed_at)));
   expiry.current=setTimeout(()=>{clear();setError("Сведения устарели. Обновите список.");},Math.min(60000,...termDelays));
  }catch(cause){if(pending.current===controller)setError(controller.signal.aborted?"Сервер не ответил вовремя.":cause instanceof Error&&cause.message!=="AI_PACKAGE_HISTORY_INVALID"?cause.message:"Сервер вернул непроверенные сведения.");}
  finally{clearTimeout(timer);if(pending.current===controller){pending.current=null;setBusy(false);}}
 }
 useEffect(()=>{
  const visibility=()=>{if(document.visibilityState!=="visible"){clear();setError("");}};
  const changed=()=>{after.current=[""];clear();setError("");};
  document.addEventListener("visibilitychange",visibility);
  window.addEventListener("apgic:client-session-established",changed);
  window.addEventListener("pagehide",changed);
  return ()=>{document.removeEventListener("visibilitychange",visibility);window.removeEventListener("apgic:client-session-established",changed);window.removeEventListener("pagehide",changed);pending.current?.abort();pending.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[]);
 return <section className="panel" aria-label="Пакеты ИИ-сессий">
  <h2>Пакеты ИИ-сессий</h2>
  <p>Только подтверждённые пакеты текстовых ИИ-сессий. Сессия учитывается после подтверждения её запуска; неиспользованные единицы не являются деньгами и не переводятся другим пользователям. Покупка пакета через этот раздел пока недоступна.</p>
  <button type="button" disabled={busy} onClick={()=>{after.current=[""];void load();}}>{busy?"Проверяем…":"Проверить пакеты"}</button>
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
