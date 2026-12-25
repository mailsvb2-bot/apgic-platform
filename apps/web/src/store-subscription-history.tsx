"use client";
import {useEffect,useRef,useState} from "react";
import type {StoreSubscriptionHistory} from "../../../packages/contracts/src/generated/apgic-v1";
import {requireStoreSubscriptionHistory} from "../../../packages/contracts/src/store-subscription-history";
const labels:Record<string,string>={INITIAL_PURCHASE:"Подтверждена первоначальная покупка",ACTIVE:"Действующая по последнему событию",GRACE:"Льготный период по последнему событию",HOLD:"Доступ приостановлен (удержание оплаты)",EXPIRED:"Подписка истекла",REVOKED:"Право отозвано",REVIEW_REQUIRED:"Требуется сверка",UNVERIFIED:"Право не подтверждено"};
const limit=20;
export function StoreSubscriptionHistoryView(){
 const [page,setPage]=useState<StoreSubscriptionHistory|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const path=useRef<string[]>([""]);
 const active=useRef<AbortController|null>(null);
 const expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 function clear(){
  active.current?.abort();active.current=null;
  if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null;}
  setPage(null);setBusy(false);
 }
 async function load(){
  clear();setError("");setBusy(true);
  const controller=new AbortController();active.current=controller;
  const timer=setTimeout(()=>controller.abort(),8000);
  try{
   const query=new URLSearchParams({limit:String(limit)});
   const after=path.current.at(-1);if(after)query.set("after",after);
   const response=await fetch("/v1/finance/subscriptions?"+query,{credentials:"include",cache:"no-store",headers:{Accept:"application/json"},signal:controller.signal});
   if(response.status===401||response.status===403)throw new Error("Сессия не подтверждена. Войдите в свой аккаунт.");
   if(response.status===404){path.current=[""];throw new Error("Страница недоступна. Обновите список.");}
   if(!response.ok)throw new Error("Не удалось получить подтверждённые подписки.");
   const data=requireStoreSubscriptionHistory(await response.json(),limit);
   if(active.current!==controller||controller.signal.aborted)return;
   setPage(data);
   expiry.current=setTimeout(()=>{clear();setError("Сведения устарели. Обновите список.");},60000);
  }catch(cause){
   if(active.current===controller)setError(controller.signal.aborted?"Сервер не ответил вовремя.":cause instanceof Error&&cause.message!=="SUBSCRIPTION_HISTORY_INVALID"?cause.message:"Сервер вернул непроверенные сведения.");
  }finally{clearTimeout(timer);if(active.current===controller){active.current=null;setBusy(false);}}
 }
 useEffect(()=>{
  const visibility=()=>{if(document.visibilityState!=="visible"){clear();setError("");}};
  document.addEventListener("visibilitychange",visibility);
  return ()=>{document.removeEventListener("visibilitychange",visibility);active.current?.abort();active.current=null;if(expiry.current!==null)clearTimeout(expiry.current);};
 },[]);
 return <section className="panel" aria-label="Подписки в магазинах приложений">
  <h2>Подписки в магазинах приложений</h2>
  <p>Показываем подтверждённые права в APGIC и последнее полученное событие магазина. Продление и отмена выполняются в исходном магазине, а не в APGIC. Срок и дата следующего списания пока не подтверждены.</p>
  <button type="button" disabled={busy} onClick={()=>{path.current=[""];void load();}}>{busy?"Проверяем…":"Проверить подписки"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<>
   <p role="status">Проверено в APGIC: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>Нет подтверждённых записей о подписках на этой странице.</p>:<ul>{page.items.map(item=><li key={item.entitlement_id}>
    <h3>{item.product_ref}</h3>
    <p>{labels[item.access_state]}. Право по подписке: {item.access_allowed?"действует":"не действует"}.</p>
    <p>{["UNVERIFIED","REVIEW_REQUIRED"].includes(item.access_state)?"Запись о покупке":"Покупка подтверждена"} {new Date(item.purchase_recorded_at).toLocaleString("ru-RU")}{item.provider_observed_at?"; последнее событие "+new Date(item.provider_observed_at).toLocaleString("ru-RU"):"; дальнейшее состояние магазина пока не подтверждено"}.</p>
    <p>Срок окончания: неизвестен.</p>
    {item.management.action==="MANAGE_EXTERNALLY"?<a href={item.management.management_target} target="_blank" rel="noopener noreferrer">Управлять подпиской в магазине</a>:<p>Путь управления не подтверждён. Обратитесь в поддержку.</p>}
   </li>)}</ul>}
   <nav aria-label="Страницы подписок">
    <button type="button" disabled={path.current.length<2||busy} onClick={()=>{path.current.pop();void load();}}>Предыдущая</button>
    <button type="button" disabled={!page.next_cursor||busy} onClick={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load();}}}>Следующая</button>
   </nav>
  </>}
 </section>;
}
