"use client";
import {useEffect,useRef,useState} from "react";
import {parseClientPersonalView} from "../../../../packages/contracts/src/client-personal";
import {defaultSpecialistFinanceReportPeriod,requireSpecialistFinanceReport,specialistFinanceReportCSV,specialistFinanceReportFilename,specialistFinanceReportPath} from "../../../../packages/contracts/src/specialist-finance-report";

export function SpecialistFinanceReportView(){
 const [period,setPeriod]=useState(defaultSpecialistFinanceReportPeriod);
 const [busy,setBusy]=useState(false),[message,setMessage]=useState(""),[error,setError]=useState("");
 const active=useRef<AbortController|null>(null);
 const revoke=()=>{active.current?.abort();active.current=null;setBusy(false);setMessage("");setError("");};
 useEffect(()=>{
  const clear=()=>revoke();
  const visibility=()=>{if(document.visibilityState!=="visible")clear();};
  window.addEventListener("apgic:client-session-established",clear);
  window.addEventListener("pagehide",clear);
  document.addEventListener("visibilitychange",visibility);
  return()=>{active.current?.abort();active.current=null;window.removeEventListener("apgic:client-session-established",clear);window.removeEventListener("pagehide",clear);document.removeEventListener("visibilitychange",visibility);};
 },[]);
 async function download(){
  if(active.current||document.visibilityState!=="visible")return;
  const controller=new AbortController();active.current=controller;setBusy(true);setError("");setMessage("");
  const timeout=setTimeout(()=>controller.abort(),15000);
  const current=()=>active.current===controller&&!controller.signal.aborted&&document.visibilityState==="visible";
  try{
   const path=specialistFinanceReportPath(period.from,period.until);
   const request=(url:string,expected?:string)=>fetch(url,{credentials:"include",cache:"no-store",redirect:"error",headers:{Accept:"application/json",...(expected?{"X-Finance-Identity":expected}:{})},signal:controller.signal});
   const owner=async()=>{
    if(!current())throw Error("FINANCE_REPORT_REVOKED");
    const scope=await request("/v1/client/personal");
    if(!scope.ok)throw Error("FINANCE_REPORT_SESSION");
    const identity=parseClientPersonalView(await scope.json()).identity_id;
    if(!current())throw Error("FINANCE_REPORT_REVOKED");
    return identity;
   };
   const identity=await owner(),response=await request(path,identity);
   if(response.status===409)throw Error("FINANCE_REPORT_TOO_LARGE");
   if(response.status===401||response.status===403)throw Error("FINANCE_REPORT_SESSION");
   if(!response.ok)throw Error("FINANCE_REPORT_UNAVAILABLE");
   const result=requireSpecialistFinanceReport(await response.json(),identity,period.from,period.until);
   if(await owner()!==identity||!current())throw Error("FINANCE_REPORT_REVOKED");
   const csv=specialistFinanceReportCSV(result);
   const href=URL.createObjectURL(new Blob([csv],{type:"text/csv;charset=utf-8"}));
   try{
    if(!current())return;
    const link=document.createElement("a");link.href=href;link.download=specialistFinanceReportFilename(period.from,period.until);
    document.body.append(link);link.click();link.remove();
    setMessage("Отчёт подготовлен: "+result.items.length+" заказов. Снимок APGIC на "+new Date(result.observed_at).toLocaleString("ru-RU")+".");
   }finally{setTimeout(()=>URL.revokeObjectURL(href),1000);}
  }catch(cause){
   if(active.current===controller){const code=cause instanceof Error?cause.message:"";setError(code==="FINANCE_REPORT_TOO_LARGE"?"В периоде более 100 заказов. Уменьшите период; отчёт не был усечён.":code==="FINANCE_REPORT_INVALID"?"Укажите даты UTC, период не более 366 дней.":code==="FINANCE_REPORT_SESSION"?"Текущая сессия не подтверждена. Войдите снова.":"Не удалось получить подтверждённый отчёт. Файл не сформирован.");}
  }finally{clearTimeout(timeout);if(active.current===controller){active.current=null;setBusy(false);}}
 }
 return <section aria-label="Выгрузка отчёта по консультациям">
  <h4>Выгрузка отчёта по консультациям</h4>
  <p>Период по дате фиксации заказа, UTC; дата окончания не включается. До 100 заказов за один полный отчёт. Суммы в копейках, неподтверждённые операции не считаются выплатой. Отчёт не является банковской выпиской или фискальным чеком.</p>
  <label>С даты UTC <input type="date" disabled={busy} value={period.from} onChange={e=>{setPeriod(p=>({...p,from:e.target.value}));setMessage("");setError("");}}/></label>
  <label>До даты UTC (не включая) <input type="date" disabled={busy} value={period.until} onChange={e=>{setPeriod(p=>({...p,until:e.target.value}));setMessage("");setError("");}}/></label>
  <button type="button" disabled={busy} onClick={()=>void download()}>{busy?"Получаем отчёт…":"Скачать CSV"}</button>
  {message&&<p role="status">{message}</p>}
  {error&&<p role="alert">{error}</p>}
 </section>;
}
