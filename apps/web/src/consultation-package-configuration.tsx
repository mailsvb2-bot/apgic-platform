"use client";
import {useEffect,useRef,useState} from "react";
import type {ConsultationPackageConfiguration,ConsultationPackageTermsInput} from "../../../packages/contracts/src/generated/apgic-v1";
import {consultationPackageMessage,consultationPackagePresentation,consultationPackagePlanningLabel,validConsultationPackagePlan,requireConsultationPackageConfiguration,requireConsultationPackageTerms,consultationPackageConfigurationPath,consultationPackageConfigurationOptions} from "../../../packages/contracts/src/consultation-package";
const minor=(text:string)=>{const m=text.trim().match(/^(\d+)(?:[.,](\d{1,2}))?$/);return m?Number(m[1])*100+Number((m[2]??"").padEnd(2,"0")):NaN;};
export function ConsultationPackageConfigurationPanel({organizationID,productID,expectedIdentity}:{organizationID:string;productID:string;expectedIdentity?:string}){
 const [config,setConfig]=useState<ConsultationPackageConfiguration|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [offer,setOffer]=useState(""),[units,setUnits]=useState(""),[days,setDays]=useState(""),[rub,setRub]=useState(""),[plan,setPlan]=useState("");
 const identity=useRef<string|null>(null),epoch=useRef(0),retry=useRef<{fingerprint:string;key:string}|null>(null),active=useRef<AbortController|null>(null);
 const samePlan=(a:number[]|undefined,b:number[]|undefined)=>JSON.stringify(a??null)===JSON.stringify(b??null);
 const path=`/v1/organizations/${organizationID}/products/${productID}/consultation-package-terms`;
 useEffect(()=>{const clear=()=>{epoch.current++;active.current?.abort();active.current=null;identity.current=null;retry.current=null;setConfig(null);setBusy(false);setError("");};window.addEventListener("apgic:client-session-established",clear);return()=>{window.removeEventListener("apgic:client-session-established",clear);epoch.current++;active.current?.abort();active.current=null;};},[path,expectedIdentity]);
 const read=async(controller:AbortController,page?:{cursor:string;revision:string})=>{
  const expected=identity.current??expectedIdentity;
  const r=await fetch(consultationPackageConfigurationPath(path,page?.cursor,page?.revision),{headers:expected?{"X-Checkout-Identity":expected}:{},credentials:"same-origin",cache:"no-store",signal:controller.signal});if(!r.ok)throw new Error("CONSULTATION_PACKAGE_CONFIGURATION_UNAVAILABLE");
  return requireConsultationPackageConfiguration(await r.json(),productID,expected,page?.revision);
 };
 async function load(input?:ConsultationPackageTermsInput,page?:{cursor:string;revision:string}){
  if(active.current)return;const controller=new AbortController();active.current=controller;const e=++epoch.current,current=()=>e===epoch.current&&!controller.signal.aborted;
  setBusy(true);setError("");const timeout=setTimeout(()=>controller.abort(),8000);
  try{
   if(input){
    const fingerprint=JSON.stringify(input);if(retry.current?.fingerprint!==fingerprint)retry.current={fingerprint,key:crypto.randomUUID()};
    const res=await fetch(path,{method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json","X-APGIC-Request":"consultation-package-v1","X-Checkout-Identity":identity.current??"","Idempotency-Key":retry.current.key},body:fingerprint,signal:controller.signal});
    if(!res.ok)throw new Error("PACKAGE_SAVE_UNCONFIRMED");
    const confirmed=requireConsultationPackageTerms(await res.json());if(confirmed.product_id!==productID||confirmed.specialist_offer_id!==input.specialist_offer_id||confirmed.revision!==input.expected_revision+1||confirmed.amount_minor!==input.amount_minor||confirmed.session_units!==input.session_units||confirmed.validity_days!==input.validity_days||!samePlan(confirmed.planned_unit_amounts_minor,input.planned_unit_amounts_minor))throw new Error("PACKAGE_SAVE_UNCONFIRMED");
    const v=await read(controller);if(!current())return;if(v.terms?.id!==confirmed.id||!samePlan(v.terms?.planned_unit_amounts_minor,input.planned_unit_amounts_minor))throw new Error("PACKAGE_SAVE_UNCONFIRMED");setConfig(v);retry.current=null;
   }else{
    const v=await read(controller,page);if(!current())return;identity.current=v.identity_id;setConfig(v);
    if(page){setOffer(consultationPackageConfigurationOptions(v).some(o=>o.id===offer)?offer:v.configured_offer?.id??"");}
    else{setOffer(v.terms?.specialist_offer_id??"");setUnits(v.terms?String(v.terms.session_units):"");setDays(v.terms?String(v.terms.validity_days):"");setRub(v.terms?String(v.terms.amount_minor/100):"");setPlan(v.terms?.planned_unit_amounts_minor?.map(v=>String(v/100)).join("; ")??"");}

   }
  }catch{
   if(e!==epoch.current)return;
   if(input&&current()){
    try{
     const v=await read(controller);if(!current())return;setConfig(v);
     const t=v.terms;
     if(t?.revision===input.expected_revision+1&&t.specialist_offer_id===input.specialist_offer_id&&t.amount_minor===input.amount_minor&&t.session_units===input.session_units&&t.validity_days===input.validity_days&&samePlan(t.planned_unit_amounts_minor,input.planned_unit_amounts_minor)){retry.current=null;setError("");return;}
     if(t?.revision!==input.expected_revision&&!(input.expected_revision===0&&!t)){setOffer(t?.specialist_offer_id??"");setUnits(t?String(t.session_units):"");setDays(t?String(t.validity_days):"");setRub(t?String(t.amount_minor/100):"");setPlan(t?.planned_unit_amounts_minor?.map(v=>String(v/100)).join("; ")??"");retry.current=null;}
    }catch{if(current())setConfig(null);}
   }else{setConfig(null);identity.current=null;}
   if(e===epoch.current)setError("Условия не подтверждены. Обновите настройки; повторная проверка не создаёт оплату.");
  }
  finally{clearTimeout(timeout);if(active.current===controller){active.current=null;setBusy(false);}}
 }
 const amount=minor(rub),n=Number(units),d=Number(days),planned=plan.trim()?plan.split(";").map(minor):undefined,valid=!!config&&consultationPackageConfigurationOptions(config).some(o=>o.id===offer)&&Number.isSafeInteger(amount)&&amount>0&&amount<=10000000000&&Number.isInteger(n)&&n>=1&&n<=1000&&Number.isInteger(d)&&d>=1&&d<=365&&(!planned||validConsultationPackagePlan(planned,n,amount));
 return <section aria-label="Условия пакета консультаций"><button type="button" disabled={busy} onClick={()=>void load()}>Настроить пакет консультаций</button>{error&&<p role="alert">{error}</p>}
  {config&&<><p>{consultationPackageMessage}</p>{config.terms&&<p role="status">Версия {config.terms.revision}: {consultationPackagePresentation(config.terms)} · {consultationPackagePlanningLabel(config.terms)}</p>}
   <form onSubmit={event=>{event.preventDefault();if(valid)void load({specialist_offer_id:offer,expected_revision:config.terms?.revision??0,session_units:n,validity_days:d,amount_minor:amount,currency:"RUB",...(planned?{planned_unit_amounts_minor:planned}:{})});}}>
    <label>Подтверждённая консультация<select value={offer} onChange={e=>setOffer(e.target.value)}><option value="">Выберите текущую услугу</option>{consultationPackageConfigurationOptions(config).map(o=><option key={o.id} value={o.id}>{o.service_name} · {o.topic_id}</option>)}</select></label>
    <label>Число консультаций<input inputMode="numeric" value={units} onChange={e=>setUnits(e.target.value)}/></label>
    <label>Срок после подтверждённой оплаты, дней<input inputMode="numeric" value={days} onChange={e=>setDays(e.target.value)}/></label>
    <label>Цена всего пакета в рублях<input inputMode="decimal" value={rub} onChange={e=>setRub(e.target.value)}/></label>
    <label>Необязательный план стоимости консультаций, ₽ через точку с запятой<textarea value={plan} onChange={e=>setPlan(e.target.value)} maxLength={20000}/></label>
    <p>Введите отдельную сумму каждой консультации; число сумм и общий итог должны точно совпадать с условиями пакета. План не определяет правила возврата и не запускает расчёты.</p>
    {planned&&!validConsultationPackagePlan(planned,n,amount)&&<p role="status">Число сумм или итог плана не совпадает с пакетом.</p>}
    <button type="submit" disabled={busy||!valid}>Сохранить условия без запуска продаж</button>
   </form>{config.next_offer_cursor&&config.offers_revision&&<button type="button" disabled={busy} onClick={()=>void load(undefined,{cursor:config.next_offer_cursor!,revision:config.offers_revision!})}>Следующие консультации</button>}{config.offers_revision&&<button type="button" disabled={busy} onClick={()=>void load()}>К началу списка консультаций</button>}{!config.eligible_offers.length&&<p>Нет подходящего отдельного продукта и подтверждённой консультации этого владельца.</p>}</>}
 </section>;
}
