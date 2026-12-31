"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {personalDateTime} from "../../../packages/contracts/src/client-personal";
import type {ConsultationPackageView,ConsultationPackageTerms,ConsultationPackagePreparation} from "../../../packages/contracts/src/generated/apgic-v1";
import {consultationPackagePath,consultationPackageReadback,consultationPackageMessage,consultationPackagePlanningLabel,consultationPackagePresentation,consultationPackagePreparationLabel,consultationPackageIdempotencyKey,requireConsultationPackagePreparation,consultationPackagePagePath,consultationPackageVisiblePreparations,consultationPackageOfferPrepared,type ConsultationPackagePage} from "../../../packages/contracts/src/consultation-package";

export function ConsultationPackagePreparationView({identity,zone,onSessionLost}:{identity:string;zone:string;onSessionLost:()=>void}){
 const [view,setView]=useState<ConsultationPackageView|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const active=useRef<AbortController|null>(null),opened=useRef(false),keys=useRef(new Map<string,string>()),page=useRef<ConsultationPackagePage>({});
 const clear=useCallback(()=>{active.current?.abort();active.current=null;setView(null);setBusy(false);},[]);
 const read=useCallback(async(controller:AbortController)=>{
  const r=await fetch(consultationPackagePagePath(page.current),{headers:{"X-Checkout-Identity":identity},credentials:"same-origin",cache:"no-store",signal:controller.signal});
  return consultationPackageReadback(r.status,r.ok?await r.json():null,identity);
 },[identity]);
 const load=useCallback(async(command?:{terms:ConsultationPackageTerms}|{cancel:ConsultationPackagePreparation},nextPage?:ConsultationPackagePage)=>{
  if(active.current)return;if(nextPage)page.current=nextPage;setBusy(true);setError("");setView(null);
  const controller=new AbortController();active.current=controller;const current=()=>active.current===controller&&!controller.signal.aborted;
  const timeout=setTimeout(()=>controller.abort(),8000);
  try{
   if(command){
    const terms="terms" in command?command.terms:null,cancel="cancel" in command?command.cancel:null;
    const id=terms?terms.id:cancel!.id;
    const key=terms?(keys.current.get(id)??consultationPackageIdempotencyKey(id)):"";
    if(terms)keys.current.set(id,key);
    try{
     const resp=await fetch(consultationPackagePath+(terms?`/${terms.product_id}/preparation`:`/preparations/${cancel!.id}`),{method:terms?"POST":"DELETE",credentials:"same-origin",cache:"no-store",headers:{"X-APGIC-Request":"consultation-package-v1","X-Checkout-Identity":identity,"Content-Type":"application/json",...(terms?{"Idempotency-Key":key}:{})},...(terms?{body:JSON.stringify({terms_id:id})}:{}),signal:controller.signal});
     if(resp.status===401||resp.status===403)throw new Error("CONSULTATION_PACKAGE_SESSION_CHANGED");
     if(!resp.ok)throw new Error("CONSULTATION_PACKAGE_UNAVAILABLE");
     const confirmed=requireConsultationPackagePreparation(await resp.json(),identity);
     if(terms&&confirmed.terms.id!==terms.id||cancel&&confirmed.id!==cancel.id)throw new Error("CONSULTATION_PACKAGE_RESPONSE_INVALID");
     if(!current())return;
     if(terms)keys.current.delete(id);
    }catch(cause){if(!current())return;if(cause instanceof Error&&cause.message==="CONSULTATION_PACKAGE_SESSION_CHANGED")throw cause;setError("Действие не подтверждено. Проверяем текущее состояние подготовки без повторного заказа.");}
   }
   const fresh=await read(controller);if(current()){
    setView(fresh);
    for(const prep of consultationPackageVisiblePreparations(fresh))if(prep.state==="CANCELLED"||prep.state==="EXPIRED")keys.current.delete(prep.terms.id);
   }
  }catch(cause){if(active.current!==controller)return;if(cause instanceof Error&&cause.message==="CONSULTATION_PACKAGE_SESSION_CHANGED"){opened.current=false;clear();onSessionLost();return;}setError("Не удалось подтвердить предложения пакетов. Повторите проверку.");}
  finally{clearTimeout(timeout);if(active.current===controller){active.current=null;setBusy(false);}}
 },[identity,read,clear,onSessionLost]);
 useEffect(()=>{
  opened.current=false;keys.current.clear();page.current={};clear();setError("");
  const change=()=>{opened.current=false;keys.current.clear();page.current={};clear();setError("");};
  const visibility=()=>{if(document.visibilityState!=="visible")clear();else if(opened.current)void load();};
  const refresh=()=>{if(opened.current&&document.visibilityState==="visible")void load();};
  document.addEventListener("visibilitychange",visibility);window.addEventListener("focus",refresh);window.addEventListener("apgic:client-session-established",change);window.addEventListener("pagehide",change);
  const timer=setInterval(refresh,5000);
  return()=>{document.removeEventListener("visibilitychange",visibility);window.removeEventListener("focus",refresh);window.removeEventListener("apgic:client-session-established",change);window.removeEventListener("pagehide",change);clearInterval(timer);active.current?.abort();active.current=null;};
 },[clear,load]);
 return <section className="personal-section" aria-label="Пакеты консультаций"><h2>Пакеты консультаций</h2><p>{consultationPackageMessage}</p>
  <button type="button" disabled={busy} onClick={()=>{opened.current=true;void load(undefined,{});}}>Проверить пакеты консультаций</button>
  {error&&<p role="alert">{error}</p>}
  {view&&<><h3>Подтверждённые условия предложения</h3>{!view.offers.length?<p>Нет настроенных предложений.</p>:<ul>{view.offers.map(t=><li key={t.id}><strong>{t.product_name}</strong><p>{t.service_name}: {consultationPackagePresentation(t)} · {consultationPackagePlanningLabel(t)}</p>
   <button type="button" disabled={busy||consultationPackageOfferPrepared(view,t.product_id)} onClick={()=>void load({terms:t})}>Подготовить без оплаты: {t.product_name}</button></li>)}</ul>}
   {view.next_offer_cursor&&<button type="button" disabled={busy} onClick={()=>{void load(undefined,{...page.current,offer:view.next_offer_cursor});}}>Следующие предложения</button>}
   {page.current.offer&&<button type="button" disabled={busy} onClick={()=>{void load(undefined,{...page.current,offer:undefined});}}>Первые предложения</button>}
   <h3>Моя подготовка</h3>{!consultationPackageVisiblePreparations(view).length?<p>Нет сохранённых подготовок.</p>:<ul>{consultationPackageVisiblePreparations(view).map(p=><li key={p.id}><strong>{p.terms.product_name}</strong><p>{consultationPackagePreparationLabel[p.state]} · {consultationPackagePresentation(p.terms)} · {consultationPackagePlanningLabel(p.terms)}</p><p>До {personalDateTime(p.expires_at,zone)} · заказ и запись не созданы.</p>{["PREPARED","STALE_TERMS","BLOCKED"].includes(p.state)?<button type="button" disabled={busy} onClick={()=>void load({cancel:p})}>Отменить подготовку: {p.terms.product_name}</button>:null}</li>)}</ul>}
   {view.next_preparation_cursor&&<button type="button" disabled={busy} onClick={()=>{void load(undefined,{...page.current,preparation:view.next_preparation_cursor});}}>Более ранняя подготовка</button>}
   {page.current.preparation&&<button type="button" disabled={busy} onClick={()=>{void load(undefined,{...page.current,preparation:undefined});}}>Последняя подготовка</button>}</>}
 </section>;
}
