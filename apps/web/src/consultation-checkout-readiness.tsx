"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import type {ConsultationCheckoutReadiness} from "../../../packages/contracts/src/generated/apgic-v1";
import {consultationCheckoutReadinessLines,consultationCheckoutReadinessPath,requireConsultationCheckoutReadiness} from "../../../packages/contracts/src/consultation-checkout-readiness";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal";
export function ConsultationCheckoutReadinessView({admin=false}:{admin?:boolean}){
 const [page,setPage]=useState<ConsultationCheckoutReadiness|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const cursor=useRef<string[]>([""]),active=useRef<AbortController|null>(null),opened=useRef(false),expiry=useRef<ReturnType<typeof setTimeout>|null>(null);
 const clear=useCallback(()=>{active.current?.abort();active.current=null;if(expiry.current!==null){clearTimeout(expiry.current);expiry.current=null}setPage(null);setBusy(false)},[]);
 const load=useCallback(async()=>{
  clear();setError("");setBusy(true);const controller=new AbortController();active.current=controller;const current=()=>active.current===controller&&!controller.signal.aborted;
  const timer=setTimeout(()=>controller.abort(),8000);
  try{
   const request=(path:string,identity?:string)=>fetch(path,{credentials:"include",cache:"no-store",headers:{Accept:"application/json",...(identity?{"X-Specialist-Identity":identity}:{})},signal:controller.signal});
   const owner=async()=>{const r=await request("/v1/client/personal");if(!r.ok)throw new Error("CONSULTATION_READINESS_SESSION_CHANGED");return parseClientPersonalView(await r.json()).identity_id;};
   const identity=await owner(),response=await request(consultationCheckoutReadinessPath(cursor.current.at(-1),admin),identity);
   if(!response.ok)throw new Error("CONSULTATION_READINESS_UNAVAILABLE");
   const result=requireConsultationCheckoutReadiness(await response.json(),identity);
   if(await owner()!==identity)throw new Error("CONSULTATION_READINESS_SESSION_CHANGED");
   if(!current())return;setPage(result);expiry.current=setTimeout(()=>{clear();if(opened.current&&document.visibilityState==="visible")void load()},5000);
  }catch{if(active.current===controller)setError("Не удалось подтвердить готовность оплаты на сервере. Обновите список.")}
  finally{clearTimeout(timer);if(active.current===controller){active.current=null;setBusy(false)}}
 },[admin,clear]);
 useEffect(()=>{
  cursor.current=[""];opened.current=false;clear();setError("");
  const refresh=()=>{clear();if(opened.current&&document.visibilityState==="visible")void load()};
  const reset=()=>{opened.current=false;cursor.current=[""];clear();setError("")};
  document.addEventListener("visibilitychange",refresh);window.addEventListener("focus",refresh);window.addEventListener("pagehide",reset);window.addEventListener("apgic:client-session-established",reset);
  return()=>{document.removeEventListener("visibilitychange",refresh);window.removeEventListener("focus",refresh);window.removeEventListener("pagehide",reset);window.removeEventListener("apgic:client-session-established",reset);clear()};
 },[load,clear]);
 const title=admin?"Готовность оплаты консультаций (администратор)":"Готовность оплаты консультаций";
 return <section className="panel" aria-label={title}><h3>{title}</h3>
  <p>Проверка действующих услуг, банковской привязки и локальной конфигурации. Это не подключение банка и не финансовая операция.</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;cursor.current=[""];void load()}}>{busy?"Проверяем…":"Проверить готовность оплаты"}</button>
  {error&&<p role="alert">{error}</p>}
  {page&&<><p role="status">Проверено: {new Date(page.observed_at).toLocaleString("ru-RU")}</p>
   {page.items.length===0?<p>Нет консультационных предложений на этой странице.</p>:<ul>{page.items.map(item=><li key={item.offer_id}>
    {admin&&<p>Предложение: {item.offer_id}</p>}{consultationCheckoutReadinessLines(item).map((line,i)=><p key={i}>{line}</p>)}
   </li>)}</ul>}
   <nav aria-label="Страницы готовности"><button type="button" disabled={busy||cursor.current.length<2} onClick={()=>{cursor.current.pop();void load()}}>Предыдущая</button><button type="button" disabled={busy||!page.next_cursor} onClick={()=>{if(page.next_cursor){cursor.current.push(page.next_cursor);void load()}}}>Следующая</button></nav>
  </>}
 </section>
}
